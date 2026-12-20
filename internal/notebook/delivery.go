package notebook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const (
	deliveryStore  = "notebook-deliveries"
	DeliveryPrefix = "bot-out-"
	SnapshotPrefix = "notebook-copy-"
	dayLayout      = "2006/01/02"
)

var deliveryID = regexp.MustCompile(`^bot-out-[a-f0-9]{40}$`)
var errDelivery = errors.New("Notebook delivery unavailable")

// A receipt lives outside the writable Notebook. No file discovered by a
// directory scan, including one with matching contents, acquires ownership.
type delivery struct {
	ID, Day, Name, Origin, SHA256, Identity string
	Modified                                int64
	Size                                    int64
}

func (d delivery) folder() string {
	kind := "artifacts"
	if strings.EqualFold(filepath.Ext(d.Name), ".a2ui") {
		kind = "cards"
	}
	return filepath.Join(kind, d.Day, d.ID)
}
func (d delivery) path() string { return filepath.Join(d.folder(), d.Name) }

func validName(s string) bool {
	switch strings.ToLower(s) {
	case "agents.md", "index.md", "memory.md", "skill.md":
		return false
	}
	return filepath.IsLocal(s) && filepath.Base(s) == s && !strings.HasPrefix(s, ".") && !strings.ContainsAny(s, "/\\:\x00\r\n#?") && len(s) <= 240
}

// Pin each component, refusing links even to other directories inside the root.
func realDir(parent *os.Root, path string, create bool) (*os.Root, error) {
	dir, err := parent.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if !filepath.IsLocal(part) || part == "." {
			dir.Close()
			return nil, errDelivery
		}
		info, e := dir.Lstat(part)
		if create && os.IsNotExist(e) {
			if e = dir.Mkdir(part, 0700); e == nil || os.IsExist(e) {
				info, e = dir.Lstat(part)
			}
		}
		if e != nil || !info.IsDir() {
			dir.Close()
			return nil, errDelivery
		}
		child, e := dir.OpenRoot(part)
		dir.Close()
		if e != nil {
			return nil, e
		}
		if current, e := child.Stat("."); e != nil || !os.SameFile(info, current) {
			child.Close()
			return nil, errDelivery
		}
		dir = child
	}
	return dir, nil
}

func store(path string, create bool) (*os.Root, error) {
	if filepath.Base(path) != DirectoryName || !filepath.IsAbs(path) {
		return nil, errDelivery
	}
	app, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer app.Close()
	return realDir(app, deliveryStore, create)
}

func exclusive(dir *os.Root, name string, data []byte) error {
	_, err := writeNew(dir, name, data)
	return err
}

func writeNew(dir *os.Root, name string, data []byte) (os.FileInfo, error) {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	created, statErr := f.Stat()
	return created, errors.Join(err, statErr, f.Close())
}

func readRegular(dir *os.Root, name string, limit int64) ([]byte, os.FileInfo, error) {
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, nil, errDelivery
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return nil, nil, errDelivery
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, nil, errDelivery
	}
	return data, info, nil
}

func readReceipt(records *os.Root, id string) (delivery, error) {
	var d delivery
	if !deliveryID.MatchString(id) {
		return d, errDelivery
	}
	dir, err := realDir(records, id, false)
	if err != nil {
		return d, err
	}
	defer dir.Close()
	raw, _, err := readRegular(dir, "receipt.json", 4096)
	if err != nil || json.Unmarshal(raw, &d) != nil || d.ID != id || !validName(d.Name) || d.Size <= 0 || d.Size > api.MaxWorkFileBytes || d.Identity == "" || d.Origin == "" {
		return delivery{}, errDelivery
	}
	if day, err := time.Parse(dayLayout, d.Day); err != nil || day.Format(dayLayout) != d.Day {
		return delivery{}, errDelivery
	}
	return d, nil
}

func (d delivery) original(dir *os.Root) ([]byte, os.FileInfo, error) {
	data, info, err := readRegular(dir, d.Name, d.Size)
	if err != nil || info.Size() != d.Size || info.ModTime().UnixNano() != d.Modified || singleFileID(dir, d.Name, info) != d.Identity || contentDigest(data) != d.SHA256 {
		return nil, nil, errDelivery
	}
	return data, info, nil
}

// StageWorkerFile publishes a new standalone copy of a checked Worker result.
// Reserving the invocation first fences retries, including interrupted writes.
// Never adopt, overwrite or regenerate a user's removed or changed copy.
func (v *Vault) StageWorkerFile(request string, file api.TaskFileCopy, now time.Time) (string, error) {
	sum := sha256.Sum256([]byte(request))
	id := DeliveryPrefix + hex.EncodeToString(sum[:20])
	if request == "" || file.ID == "" || !validName(file.Name) || file.Bytes <= 0 || file.Bytes > api.MaxWorkFileBytes {
		return "", errDelivery
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	records, err := store(v.path, true)
	if err != nil {
		return "", err
	}
	defer records.Close()
	d := delivery{ID: id, Day: now.Format(dayLayout), Name: file.Name, Origin: contentDigest([]byte(file.ID)), SHA256: file.SHA256, Size: file.Bytes}
	if err = records.Mkdir(id, 0700); os.IsExist(err) {
		if _, e := records.Lstat(filepath.Join(id, "retired")); !os.IsNotExist(e) {
			return "", errDelivery
		}
		old, e := readReceipt(records, id)
		if e != nil || old.Name != d.Name || old.Origin != d.Origin || old.SHA256 != d.SHA256 {
			return "", errDelivery
		}
		dir, e := realDir(v.root, old.folder(), false)
		if e != nil {
			return "", e
		}
		defer dir.Close()
		if _, _, e = old.original(dir); e != nil {
			return "", e
		}
		return filepath.Join(v.path, old.path()), nil
	} else if err != nil {
		return "", err
	}
	record, err := realDir(records, id, false)
	if err != nil {
		return "", err
	}
	defer record.Close()
	src, err := os.OpenRoot(filepath.Dir(file.Path))
	if err != nil {
		return "", err
	}
	data, _, err := readRegular(src, filepath.Base(file.Path), d.Size)
	src.Close()
	if err != nil || int64(len(data)) != d.Size || contentDigest(data) != d.SHA256 {
		return "", errDelivery
	}
	day, err := realDir(v.root, filepath.Dir(d.folder()), true)
	if err != nil {
		return "", err
	}
	defer day.Close()
	if err = day.Mkdir(id, 0700); err != nil {
		return "", err
	}
	dir, err := realDir(day, id, false)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	created, err := writeNew(dir, d.Name, data)
	if err != nil {
		return "", err
	}
	info, err := dir.Lstat(d.Name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(created, info) {
		return "", errDelivery
	}
	d.Identity = singleFileID(dir, d.Name, info)
	d.Modified = info.ModTime().UnixNano()
	raw, err := json.Marshal(d)
	if err != nil || d.Identity == "" || exclusive(record, "receipt.json", raw) != nil {
		return "", errDelivery
	}
	return filepath.Join(v.path, d.path()), nil
}

// RetainSnapshot captures independent bytes for a live message only.
func RetainSnapshot(path, original string) (string, bool) {
	id := filepath.Base(filepath.Dir(original))
	if !deliveryID.MatchString(id) {
		return "", false
	}
	records, err := store(path, false)
	if err != nil {
		return "", false
	}
	defer records.Close()
	d, err := readReceipt(records, id)
	if err != nil || filepath.Join(path, d.path()) != original {
		return "", false
	}
	snapshot := filepath.Join(filepath.Dir(path), deliveryStore, id, "copy", d.Name)
	app, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", false
	}
	defer app.Close()
	vault, err := realDir(app, DirectoryName, false)
	if err != nil {
		return "", false
	}
	defer vault.Close()
	dir, err := realDir(vault, d.folder(), false)
	if err != nil {
		return "", false
	}
	defer dir.Close()
	data, _, err := d.original(dir)
	if err != nil {
		return "", false
	}
	dst, err := realDir(records, filepath.Join(id, "copy"), true)
	if err != nil {
		return "", false
	}
	defer dst.Close()
	if err = exclusive(dst, d.Name, data); err != nil && !os.IsExist(err) {
		return "", false
	}
	_, err = VerifiedSnapshot(snapshot)
	return snapshot, err == nil
}

func VerifiedSnapshot(snapshot string) (string, error) {
	parent := filepath.Dir(snapshot)
	entry := filepath.Dir(parent)
	root := filepath.Dir(entry)
	if filepath.Base(parent) != "copy" || filepath.Base(root) != deliveryStore || !filepath.IsAbs(snapshot) {
		return "", errDelivery
	}
	records, err := store(filepath.Join(filepath.Dir(root), DirectoryName), false)
	if err != nil {
		return "", errDelivery
	}
	defer records.Close()
	d, err := readReceipt(records, filepath.Base(entry))
	if err != nil || d.Name != filepath.Base(snapshot) {
		return "", errDelivery
	}
	dir, err := realDir(records, filepath.Join(d.ID, "copy"), false)
	if err != nil {
		return "", errDelivery
	}
	defer dir.Close()
	data, _, err := readRegular(dir, d.Name, d.Size)
	if err != nil || contentDigest(data) != d.SHA256 {
		return "", errDelivery
	}
	return snapshot, nil
}

func contentDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
