package notebook

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"
)

const retentionDays = 30

const deliveryIDSize = len(DeliveryPrefix) + 40

// Maintenance reads committed IM rows and checks the original adapter's
// current handle. A tool return, a path, or a successful projection alone
// cannot establish delivery.
type Maintenance struct {
	Messages func(context.Context) ([]api.Item, error)
	Resolve  func(string) (string, error)
	Idle     func() bool
	lastDay  string
}

type candidate struct {
	delivery
	delivered bool
}

// Sweep runs on a single app-owned loop. Count complete local dates after
// both creation and last delivery, excluding today and the event day.
func (m *Maintenance) Sweep(ctx context.Context, path string, now time.Time) {
	today := now.Format(dayLayout)
	if today <= m.lastDay || ctx.Err() != nil {
		return
	}
	records, err := store(path, false)
	if err != nil {
		m.lastDay = today
		return
	}
	defer records.Close()
	if !m.Idle() {
		return
	}
	m.lastDay = today
	app, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return
	}
	defer app.Close()
	vault, err := realDir(app, DirectoryName, false)
	if err != nil {
		return
	}
	defer vault.Close()
	cutoff := now.AddDate(0, 0, -retentionDays).Format(dayLayout)
	entries, err := fs.ReadDir(records.FS(), ".")
	if err != nil {
		return
	}
	pending := map[string]*candidate{}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if !e.IsDir() || !deliveryID.MatchString(e.Name()) {
			continue
		}
		d, err := readReceipt(records, e.Name())
		if err != nil || d.Day >= cutoff {
			continue
		}
		if _, err := records.Lstat(filepath.Join(d.ID, "retired")); !os.IsNotExist(err) {
			continue
		}
		if info, err := vault.Lstat(d.path()); err == nil && info.Mode().IsRegular() {
			pending[d.ID] = &candidate{delivery: d}
		}
	}
	if len(pending) == 0 {
		return
	}
	items, err := m.Messages(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		m.checkMessage(pending, path, item, cutoff, now.Location())
	}
	for id, c := range pending {
		if !c.delivered {
			delete(pending, id)
		}
	}
	if len(pending) == 0 || protectReferences(ctx, vault, pending) != nil {
		return
	}
	for _, c := range pending {
		if ctx.Err() == nil {
			m.retire(vault, records, c.delivery)
		}
	}
}

// Every original path, absolute or relative, contains its unique delivery
// directory. Match that component without resolving paths from user content.
// The caller owns this scratch buffer. Decode valid percent escapes in place
// so an unrelated literal '%' cannot hide a reference.
func protectText(pending map[string]*candidate, data []byte) {
	if len(data) < deliveryIDSize || bytes.IndexByte(data, '-') < 0 && bytes.IndexByte(data, '%') < 0 {
		return
	}
	n := 0
	for i := 0; i < len(data); i++ {
		b := data[i]
		if b == '%' && i+2 < len(data) {
			if _, err := hex.Decode(data[n:n+1], data[i+1:i+3]); err == nil {
				b = data[n]
				i += 2
			}
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		data[n] = b
		n++
	}
	data = data[:n]
	for len(data) >= deliveryIDSize && len(pending) > 0 {
		i := bytes.Index(data, []byte(DeliveryPrefix))
		if i < 0 || len(data)-i < deliveryIDSize {
			return
		}
		delete(pending, string(data[i:i+deliveryIDSize]))
		data = data[i+len(DeliveryPrefix):]
	}
}

func (m *Maintenance) checkMessage(pending map[string]*candidate, path string, item api.Item, cutoff string, loc *time.Location) {
	// A path left in prose (including a user request to keep it), an
	// unresolved citation or any path-backed link vetoes reclamation.
	protectText(pending, []byte(item.Text))
	for _, link := range item.Links {
		base, _, _ := strings.Cut(link.Destination, "#sha256=")
		target := markdownfile.Path(base)
		card := strings.EqualFold(filepath.Ext(target), ".a2ui")
		if !filepath.IsAbs(target) {
			target = filepath.Join(path, target)
		}
		id := filepath.Base(filepath.Dir(target))
		c := pending[id]
		if c == nil {
			protectText(pending, []byte(link.Destination))
			continue
		}
		if target != filepath.Join(path, c.path()) || item.Kind != "assistant" || item.Status != "completed" || item.ChatHistoryOnly || item.ChatOwner == "" || item.WorkerPhase == "commentary" ||
			item.SeenAt <= 0 || time.UnixMicro(item.SeenAt).In(loc).Format(dayLayout) >= cutoff ||
			link.File.Name != c.Name || link.File.A2UI != card || !m.independent(link.File, c.delivery) {
			delete(pending, id)
			continue
		}
		c.delivered = true
	}
}

func (m *Maintenance) independent(file api.Artifact, d delivery) bool {
	if file.A2UI && !strings.HasPrefix(file.ID, "chat-a2ui-") || !file.A2UI && !strings.HasPrefix(file.ID, SnapshotPrefix) {
		return false
	}
	path, err := m.Resolve(file.ID)
	if err != nil || filepath.Base(path) != d.Name {
		return false
	}
	if file.A2UI {
		return filepath.Base(filepath.Dir(path)) == d.SHA256
	}
	return filepath.Base(filepath.Dir(filepath.Dir(path))) == d.ID
}

type referenceBuffer [64 << 10]byte

// Only inspect possible references. Generated history, navigation, private
// runtime files and received attachments are never maintenance targets.
func protectReferences(ctx context.Context, vault *os.Root, pending map[string]*candidate) error {
	var buf referenceBuffer
	return fs.WalkDir(vault.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(pending) == 0 {
			return fs.SkipAll
		}
		if e.IsDir() {
			if name == HistoryDirectory || name != "." && strings.HasPrefix(e.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if e.Type()&os.ModeSymlink != 0 {
			dest, err := vault.Readlink(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			protectText(pending, []byte(dest))
			return nil
		}
		if name == "INDEX.md" || !e.Type().IsRegular() {
			return nil
		}
		return buf.protectFile(ctx, vault, filepath.FromSlash(name), pending)
	})
}

func (buf *referenceBuffer) protectFile(ctx context.Context, vault *os.Root, name string, pending map[string]*candidate) error {
	info, err := vault.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return errDelivery
	}
	f, err := vault.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return errDelivery
	}
	if err := buf.scan(ctx, f, info.Size(), pending); err != nil {
		return err
	}
	// A short read, replacement or concurrent edit makes absence uncertain.
	after, err := vault.Lstat(name)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return errDelivery
	}
	return nil
}

// Scan only the initial extent, without a suffix, line or total file size
// cutoff. Overlap by the longest possible percent-encoded ID minus one.
func (buf *referenceBuffer) scan(ctx context.Context, r io.ReaderAt, size int64, pending map[string]*candidate) error {
	const overlap = 3*deliveryIDSize - 1
	for off := int64(0); off < size && len(pending) > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := buf[:min(int64(len(buf)), size-off)]
		n, err := r.ReadAt(block, off)
		if err != nil {
			return err
		}
		if n != len(block) {
			return io.ErrUnexpectedEOF
		}
		protectText(pending, block)
		if off+int64(len(block)) == size {
			break
		}
		off += int64(len(block) - overlap)
	}
	return nil
}

// A bundle is single-file by construction. Keep the entire bundle if it
// contains a hold marker, a companion, a link or any unknown entry.
func (m *Maintenance) retire(vault, records *os.Root, d delivery) {
	dir, err := realDir(vault, d.folder(), false)
	if err != nil {
		return
	}
	defer dir.Close()
	_, prior, err := d.original(dir)
	if err != nil || !m.Idle() {
		return
	}
	files, err := fs.ReadDir(dir.FS(), ".")
	if err != nil || len(files) != 1 || files[0].Name() != d.Name {
		return
	}
	current, err := dir.Lstat(d.Name)
	if err != nil || !os.SameFile(prior, current) || current.ModTime() != prior.ModTime() || current.Size() != prior.Size() || singleFileID(dir, d.Name, current) != d.Identity {
		return
	}
	// Consume deletion authority before unlinking. An interruption can
	// strand one copy, but a later replacement can never inherit this claim.
	record, err := realDir(records, d.ID, false)
	if err != nil {
		return
	}
	defer record.Close()
	if exclusive(record, "retired", []byte(d.SHA256)) != nil {
		return
	}
	if _, _, err := d.original(dir); err != nil {
		return
	}
	files, err = fs.ReadDir(dir.FS(), ".")
	if err == nil && len(files) == 1 && files[0].Name() == d.Name {
		_ = dir.Remove(d.Name)
	}
}
