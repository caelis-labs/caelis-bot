package bot

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const caelisMCPBridgeVersion = 4

// Local control packet only. The MCP request handler always assigns the
// tool protocol version itself, regardless of client-supplied parameters.
const residentLaunchVersion = 5

// Match the effective stdio launch identity from Core #412. Only the digest
// crosses the private bridge. Never retain or log the process environment.
func residentLaunchDigest() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	entries := os.Environ()
	if runtime.GOOS == "windows" {
		for i, entry := range entries {
			key, v, _ := strings.Cut(entry, "=")
			entries[i] = strings.ToUpper(key) + "=" + v
		}
	}
	slices.Sort(entries)
	sum := sha256.Sum256(encoded(struct {
		Path string
		Env  []string
	}{path, entries}))
	return hex.EncodeToString(sum[:])
}

func (b *Bridge) recordResidentLaunch(req toolRequest) toolResult {
	hash, err := hex.DecodeString(req.Scope)
	if err != nil || len(hash) != sha256.Size || req.Name != "" || len(req.ID) != 0 ||
		b.runtime.provider != "caelis" || b.caelisMCPToken == "" || b.life.Err() != nil ||
		subtle.ConstantTimeCompare([]byte(req.Token), []byte(b.caelisMCPToken)) != 1 {
		return result(nil, errors.New("invalid private launch"))
	}
	b.sourceMu.Lock()
	b.launchDigest = req.Scope
	b.sourceMu.Unlock()
	return result(nil, nil)
}

func (b *Bridge) residentSource(path string) (string, []api.ToolDefinition) {
	c, err := readResidentMCPConnection(path)
	if err != nil || c.Scope != "" || c.Endpoint != b.listener.Endpoint() || c.Token != b.caelisMCPToken || b.life.Err() != nil || !bytes.Equal(encoded(c.Catalog), encoded(b.catalog)) {
		return "", nil
	}
	b.sourceMu.Lock()
	defer b.sourceMu.Unlock()
	return b.launchDigest, c.Catalog
}

const codexConnectionEnv = "CAELIS_BOT_CONNECTION_FILE"

// Keep the bearer outside the Notebook and scope the stable path to the
// persisted Bot identity. Recreating a profile must not adopt old children.
func (b *Bridge) publishCodexMCP() (string, error) {
	root, err := filepath.Abs(b.runtime.path)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(root), ".codex-mcp")
	if err := localstate.EnsurePrivateDirectory(dir); err != nil {
		return "", err
	}
	if !privateCodexDirectory(dir) {
		return "", errors.New("invalid private Codex MCP directory")
	}
	b.runtime.mu.Lock()
	id := b.runtime.state.ID
	b.runtime.mu.Unlock()
	digest := sha256.Sum256([]byte(root + "\x00" + id))
	path := filepath.Join(dir, hex.EncodeToString(digest[:])+".json")
	c := residentMCPConnection{CodexPath: path, Endpoint: b.listener.Endpoint(), Token: b.token, Catalog: b.catalog}
	return path, localstate.Write(path, c)
}

func privateCodexDirectory(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && localstate.HasPrivateMode(dir, info, 0700)
}

func readCodexMCP(path string) (residentMCPConnection, error) {
	if filepath.IsAbs(path) && privateCodexDirectory(filepath.Dir(path)) {
		return readPrivateConnection(path, true)
	}
	return residentMCPConnection{}, errors.New("invalid private Codex MCP connection")
}

type residentMCPConnection struct {
	CodexPath string               `json:"codexPath,omitempty"`
	Scope     string               `json:"scope,omitempty"`
	Endpoint  string               `json:"endpoint"`
	Token     string               `json:"token"`
	Catalog   []api.ToolDefinition `json:"catalog"`
}

func (b *Bridge) publishCaelisMCP(notebook string) (string, error) {
	return b.publishScopedMCP(notebook, "")
}

func (b *Bridge) publishScopedMCP(notebook, scope string) (string, error) {
	if !filepath.IsAbs(notebook) || scope != "" && (!filepath.IsLocal(scope) || filepath.Base(scope) != scope) {
		return "", errors.New("Resident MCP requires the private Notebook directory")
	}
	dir := filepath.Join(notebook, ".bot-runtime")
	if err := localstate.EnsurePrivateDirectory(dir); err != nil {
		return "", err
	}
	name := "resident-mcp-v2.json"
	if b.runtime.provider != "caelis" {
		name = b.runtime.provider + "-resident-mcp-v2.json"
	}
	if scope != "" {
		name = scope + ".json"
	}
	path := filepath.Join(dir, name)
	if err := localstate.Write(path, residentMCPConnection{Scope: scope, Endpoint: b.listener.Endpoint(), Token: b.caelisMCPToken, Catalog: b.catalog}); err != nil {
		return "", err
	}
	return path, nil
}

// RunStdioArgs uses the environment for Codex and the resident Notebook
// connection file for the standard stdio child.
func RunStdioArgs(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return RunStdio(in, out)
	}
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		return errors.New("invalid Bot resident MCP launch")
	}
	path := args[0]
	connection, err := readResidentMCPConnection(path)
	if err != nil {
		return err
	}
	catalog, err := json.Marshal(connection.Catalog)
	if err != nil {
		return err
	}
	env := map[string]string{"CAELIS_BOT_SERVICE_NAME": "caelis_bot", "CAELIS_BOT_TOOL_CATALOG": string(catalog)}
	// Report the actual startup snapshot on this private channel. A retained
	// child can reconnect after the resident restarts without replaying a call.
	var launch, reported string
	if filepath.Base(path) == "resident-mcp-v2.json" && connection.Scope == "" {
		launch = residentLaunchDigest()
	}
	report := func(c residentMCPConnection) {
		if launch != "" && reported != c.Token {
			forwardOnce(c.Endpoint, toolRequest{Token: c.Token, Version: residentLaunchVersion, Scope: launch})
			reported = c.Token
		}
	}
	report(connection)
	instance := rand.Text()
	return serveStdio(in, out, func(key string) string { return env[key] }, func(call toolRequest) toolResult {
		// Core may retain its stdio child while Bot restarts. Read the
		// latest connection before calls and preserve one identity on retry.
		connection, err := readResidentMCPConnection(path)
		if err != nil {
			return compactError("runtime_unavailable", err)
		}
		report(connection)
		call.ID, _ = json.Marshal(instance + ":" + string(call.ID))
		call.Token, call.Version, call.Scope = connection.Token, caelisMCPBridgeVersion, connection.Scope
		return forward(connection.Endpoint, call)
	})
}

func readResidentMCPConnection(path string) (residentMCPConnection, error) {
	return readPrivateConnection(path, false)
}

func readPrivateConnection(path string, codex bool) (residentMCPConnection, error) {
	var connection residentMCPConnection
	invalid := errors.New("Bot resident MCP connection is unavailable")
	prior, err := os.Lstat(path)
	if err != nil || !prior.Mode().IsRegular() || !localstate.RestrictedAccess(path, prior) {
		return connection, invalid
	}
	file, err := os.Open(path)
	if err != nil {
		return connection, invalid
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(prior, current) || !localstate.RestrictedAccess(path, current) {
		return connection, invalid
	}
	dec := json.NewDecoder(io.LimitReader(file, 128<<10))
	err = dec.Decode(&connection)
	if err != nil || connection.Endpoint == "" || connection.Token == "" || len(connection.Catalog) == 0 {
		return residentMCPConnection{}, invalid
	}
	if codex {
		if connection.CodexPath != path || connection.Scope != "" || current.Size() > 128<<10 || dec.Decode(new(any)) != io.EOF {
			return residentMCPConnection{}, invalid
		}
	} else if connection.CodexPath != "" {
		return residentMCPConnection{}, invalid
	}
	return connection, nil
}
