package weixin

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Match the four-item and 8 MiB per-file limits of the Caelis resident path.
const (
	maxInboundMedia = 4
	maxInboundBytes = 8 << 20
)

const (
	mediaFailed   = "input_media_failed"
	mediaTooLarge = "input_media_too_large"
	mediaRejected = "input_media_rejected"
)

var errMediaDownload = errors.New("attachment download unavailable")

type inboundMedia struct {
	Media  cdnMedia `json:"media"`
	Image  bool     `json:"image,omitempty"`
	AESKey string   `json:"imageKey,omitempty"`
	Name   string   `json:"name,omitempty"`
	MD5    string   `json:"md5,omitempty"`
	Length string   `json:"length,omitempty"`
	Offset int      `json:"offset"`
}

// Only top-level iLink items describe content in this new message. In
// particular, a quote or thumbnail cannot supply a download target.
func mediaOf(msg message, in *inbound) {
	var text strings.Builder
	for _, item := range msg.Items {
		switch item.Type {
		case 1:
			if item.Text != nil && item.Text.Text != "" {
				if text.Len() > 0 {
					text.WriteByte('\n')
				}
				text.WriteString(item.Text.Text)
			}
			continue
		case 2, 4:
		default:
			continue
		}
		if len(in.Media) == maxInboundMedia {
			in.MediaIssue = mediaTooLarge
			break
		}
		var media inboundMedia
		media.Offset = text.Len()
		if item.Type == 2 && item.Image != nil {
			media.Image, media.Media, media.AESKey = true, item.Image.Media, item.Image.AESKey
		} else if item.Type == 4 && item.File != nil {
			media.Media, media.Name, media.MD5, media.Length = item.File.Media, item.File.Name, item.File.MD5, item.File.Len
			if media.Name == "" {
				media.Name = fmt.Sprintf("Weixin-file-%d", len(in.Media)+1)
			}
		}
		// Check fields before journaling. Keep only the active CDN locator.
		if media.Media.FullURL != "" {
			media.Media.QueryParam = ""
		}
		if media.AESKey != "" {
			media.Media.AESKey = ""
		}
		if _, err := mediaDownloadURL(media.Media); err != nil || len(media.AESKey) > 32 || len(media.Media.AESKey) > 44 ||
			len(media.MD5) > 32 || len(media.Length) > 20 || !media.Image && !safeInboundName(media.Name) {
			in.MediaIssue = mediaFailed
			break
		}
		in.Media = append(in.Media, media)
	}
	if in.MediaIssue != "" {
		in.Media = nil
		return
	}
	if len(in.Media) == 0 {
		return
	}
	raw := text.String()
	leading := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
	for i := range in.Media {
		in.Media[i].Offset = min(len(in.Text), max(0, in.Media[i].Offset-leading))
	}
}

func safeInboundName(name string) bool {
	if !fileName(name) || len(name) > 200 || strings.TrimSpace(name) != name ||
		strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.ContainsAny(name, `<>:"|?*`) {
		return false
	}
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) {
		return false
	}
	// Apply the Windows device-name restriction on every host.
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	stem = strings.TrimRight(stem, " ")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if n, ok := strings.CutPrefix(stem, prefix); ok && len([]rune(n)) == 1 && strings.Contains("123456789¹²³", n) {
			return false
		}
	}
	return true
}

func mediaDownloadURL(media cdnMedia) (string, error) {
	target := media.FullURL
	if target == "" && media.QueryParam != "" && len(media.QueryParam) <= 8<<10 {
		target = defaultCDN + "/download?encrypted_query_param=" + url.QueryEscape(media.QueryParam)
	}
	u, err := url.Parse(target)
	if len(target) > 8<<10 || err != nil || u.Scheme != "https" || u.Host != "novac2c.cdn.weixin.qq.com" ||
		u.User != nil || u.Fragment != "" || u.EscapedPath() != "/c2c/download" || u.RawQuery == "" {
		return "", errors.New("attachment download address unavailable")
	}
	return u.String(), nil
}

func (m inboundMedia) key() ([]byte, error) {
	if m.Image && m.AESKey != "" {
		if key, err := hex.DecodeString(m.AESKey); err == nil && len(key) == aes.BlockSize {
			return key, nil
		}
		return nil, errors.New("invalid attachment key")
	}
	if m.Image && m.Media.AESKey == "" {
		return nil, nil // iLink also serves plaintext images.
	}
	key, err := base64.StdEncoding.DecodeString(m.Media.AESKey)
	if err == nil && len(key) == aes.BlockSize*2 {
		key, err = hex.DecodeString(string(key))
	}
	if err != nil || len(key) != aes.BlockSize {
		return nil, errors.New("invalid attachment key")
	}
	return key, nil
}

func decryptMedia(data, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("invalid attachment ciphertext")
	}
	for i := 0; i < len(data); i += aes.BlockSize {
		block.Decrypt(data[i:i+aes.BlockSize], data[i:i+aes.BlockSize])
	}
	n := int(data[len(data)-1])
	if n < 1 || n > aes.BlockSize {
		return nil, errors.New("invalid attachment padding")
	}
	for _, v := range data[len(data)-n:] {
		if v != byte(n) {
			return nil, errors.New("invalid attachment padding")
		}
	}
	return data[:len(data)-n], nil
}

func (p *protocol) downloadMedia(ctx context.Context, m inboundMedia) ([]byte, error) {
	target, err := mediaDownloadURL(m.Media)
	if err != nil {
		return nil, err
	}
	key, err := m.key()
	if err != nil {
		return nil, err
	}
	size := int64(-1)
	if m.Length != "" {
		size, err = strconv.ParseInt(m.Length, 10, 64)
		if err != nil || size < 0 {
			return nil, errors.New("invalid attachment length")
		}
		if size > maxInboundBytes {
			return nil, errInboundSize
		}
	}
	limit := int64(maxInboundBytes)
	if key != nil {
		limit += aes.BlockSize
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errMediaDownload
	}
	req.Header.Set("Accept-Encoding", "identity")
	// Use a credential-free request and refuse redirects even with an injected client.
	client := http.Client{Transport: p.client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errMediaDownload
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return nil, errMediaDownload
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("attachment download rejected")
	}
	if resp.ContentLength > limit {
		return nil, errInboundSize
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errMediaDownload
	}
	if int64(len(data)) > limit {
		return nil, errInboundSize
	}
	if key != nil {
		data, err = decryptMedia(data, key)
		if err != nil {
			return nil, err
		}
	}
	if len(data) > maxInboundBytes {
		return nil, errInboundSize
	}
	if size >= 0 && int64(len(data)) != size {
		return nil, errors.New("attachment length mismatch")
	}
	if m.MD5 != "" {
		checksum := md5.Sum(data) // iLink's optional plaintext integrity metadata.
		if !strings.EqualFold(m.MD5, hex.EncodeToString(checksum[:])) {
			return nil, errors.New("attachment checksum mismatch")
		}
	}
	return data, nil
}

var errInboundSize = errors.New("attachment size limit")

func prepareInboundMedia(ctx context.Context, p *protocol, in inbound, dir string) ([]api.InputFile, []int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var files []api.InputFile
	var offsets []int
	for i, m := range in.Media {
		work, stop := context.WithTimeout(ctx, 12*time.Second)
		data, err := p.downloadMedia(work, m)
		stop()
		if errors.Is(err, errMediaDownload) && ctx.Err() == nil {
			work, stop = context.WithTimeout(ctx, 12*time.Second)
			data, err = p.downloadMedia(work, m)
			stop()
		}
		if err != nil {
			return nil, nil, err
		}
		name := m.Name
		if m.Image {
			extension := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}[http.DetectContentType(data)]
			if extension == "" {
				return nil, nil, errors.New("attachment is not a supported image")
			}
			name = fmt.Sprintf("Weixin-%d%s", i+1, extension)
		}
		if !safeInboundName(name) {
			return nil, nil, errors.New("invalid attachment file name")
		}
		path := filepath.Join(dir, fmt.Sprintf("%d-%s", i, name))
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, nil, err
		}
		err = localstate.ProtectOpenFile(file)
		if err == nil {
			_, err = file.Write(data)
		}
		if err := errors.Join(err, file.Close()); err != nil {
			return nil, nil, err
		}
		files = append(files, api.InputFile{Name: name, Path: path})
		offsets = append(offsets, m.Offset)
	}
	return files, offsets, ctx.Err()
}

// Checkpoint the outcome before publishing a single user-facing notice. A
// missing phone window still leaves the rejected row and a settings status.
func (b *Bridge) finishMediaFailure(ctx context.Context, p *protocol, in inbound, index int, outcome, issue string) {
	b.mu.Lock()
	inbox := append([]inbound(nil), b.state.Inbox...)
	priorInput, existed := b.state.Inputs[in.ID]
	priorIssue := b.state.InboundIssue
	b.state.Inputs[in.ID], b.state.InboundIssue = outcome, issue
	b.state.Inbox = append(b.state.Inbox[:index], b.state.Inbox[index+1:]...)
	if b.saveLocked() != nil {
		b.state.Inbox, b.state.InboundIssue = inbox, priorIssue
		if existed {
			b.state.Inputs[in.ID] = priorInput
		} else {
			delete(b.state.Inputs, in.ID)
		}
		b.mu.Unlock()
		return
	}
	owner := b.state.OwnerID
	b.mu.Unlock()
	if b.host.RecordInput != nil {
		b.recordInput(owner, in, outcome)
	}
	if p != nil {
		body := "微信附件未能接收，消息未发送给 Bot。请重新发送附件。"
		switch issue {
		case mediaTooLarge:
			body = "微信附件超出限制，消息未发送给 Bot。每条最多 4 个附件，单个最多 8 MB。"
		case mediaRejected:
			body = "带附件的消息未提交。请在 Caelis Bot 中检查原消息或单独发送命令。"
		case "input_uncertain":
			body = "带附件的消息提交结果不确定。请先在 Caelis Bot 核对原消息。"
		}
		b.sendControl(ctx, p, in, body)
	}
}
