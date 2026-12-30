package wirejson

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"unicode/utf8"
)

// The default projection admits messages and lifecycle facts. Worker display
// readers opt into bounded original text or typed tool blocks.
var ErrTooLarge = errors.New("projected JSON too large")
var ErrInvalid = errors.New("invalid JSON")

const maxWireFrame = 8 * 1024 * 1024

type Header struct {
	ID       json.RawMessage
	Method   string
	ThreadID string
}

type wireReader struct {
	r        *bufio.Reader
	out      bytes.Buffer
	overflow bool
	header   Header
	path     []string
	opaque   bool
	line     bool
	started  bool
	limit    int
	options  projection
	display  *wireReader
}

type projection struct {
	commandOutput func(Header) bool
	workerFeed    bool
}

func Read(r *bufio.Reader) ([]byte, Header, error) {
	return read(r, false, projection{})
}

func ReadLine(r *bufio.Reader) ([]byte, Header, error) {
	return read(r, true, projection{})
}

// ReadCommandResult permits bounded aggregated command output when allowed
// by the caller for this envelope. JSON property order is unrestricted.
func ReadCommandResult(r *bufio.Reader, line bool, allow func(Header) bool) ([]byte, Header, error) {
	return read(r, line, projection{commandOutput: allow})
}

func ReadWorkerFeed(r *bufio.Reader) ([]byte, Header, error) {
	return read(r, false, projection{workerFeed: true})
}

func read(r *bufio.Reader, line bool, options projection) ([]byte, Header, error) {
	p := &wireReader{r: r, line: line, options: options}
	if err := p.value(true, false, 0); err != nil {
		return nil, p.header, err
	}
	// The ID can follow the result. Select the budget only after draining
	// the envelope, even when the optional display projection overflowed.
	selected := p
	if p.display != nil && options.commandOutput(p.header) {
		selected = p.display
	}
	if selected.overflow {
		return nil, p.header, ErrTooLarge
	}
	if !json.Valid(selected.out.Bytes()) {
		return nil, p.header, ErrInvalid
	}
	return selected.out.Bytes(), p.header, nil
}

func (p *wireReader) write(b byte, keep bool) {
	if p.display != nil {
		p.display.write(b, keep)
	}
	if !keep || p.overflow {
		return
	}
	limit := p.limit
	if limit == 0 {
		limit = maxWireFrame
	}
	if p.out.Len() >= limit {
		p.overflow = true
		return
	}
	p.out.WriteByte(b)
}
func (p *wireReader) next() (byte, error) {
	for {
		b, err := p.r.ReadByte()
		if err != nil {
			return 0, err
		}
		if p.line && p.started && (b == '\n' || b == '\r') {
			return 0, ErrInvalid
		}
		if b != ' ' && b != '\n' && b != '\r' && b != '\t' {
			p.started = true
			return b, nil
		}
	}
}
func (p *wireReader) string(first byte, keep, key bool) ([]byte, error) {
	var raw []byte
	if key {
		raw = append(raw, first)
	}
	escaped := false
	for {
		b, err := p.r.ReadByte()
		if err != nil {
			return nil, err
		}
		p.write(b, keep)
		if key {
			if len(raw) > 4096 {
				return nil, ErrInvalid
			}
			raw = append(raw, b)
		}
		if b == '"' && !escaped {
			return raw, nil
		}
		if b < 0x20 {
			return nil, ErrInvalid
		}
		if escaped {
			escaped = false
		} else {
			escaped = b == '\\'
		}
	}
}
func (p *wireReader) value(keep, item bool, depth int) error {
	if depth > 256 {
		return ErrInvalid
	}
	b, err := p.next()
	if err != nil {
		return err
	}
	p.write(b, keep)
	switch b {
	case '"':
		_, err = p.string(b, keep, false)
		return err
	case '{':
		b, err = p.next()
		if err != nil {
			return err
		}
		if b == '}' {
			p.write(b, keep)
			return nil
		}
		_ = p.r.UnreadByte()
		written, displayWritten := false, false
		for {
			b, err = p.next()
			if err != nil {
				return err
			}
			if b != '"' {
				return ErrInvalid
			}
			raw, err := p.string(b, false, true)
			if err != nil {
				return err
			}
			var name string
			if json.Unmarshal(raw, &name) != nil {
				return ErrInvalid
			}
			b, err = p.next()
			if err != nil {
				return err
			}
			if b != ':' {
				return ErrInvalid
			}
			toolUpdate := slices.Contains(p.path, "update")
			retain := keep
			bounded := 0
			if !p.opaque {
				if slices.Contains(p.path, "content") && (name == "data" || name == "base64" || item && name == "url") {
					retain = false
				}
				if item && (name == "arguments" || name == "result") {
					retain = false
				}
				if item && name == "aggregatedOutput" {
					if retain && p.options.commandOutput != nil {
						// Fork lazily. Both buffers have the same fixed frame cap.
						if p.display == nil {
							p.display = &wireReader{r: p.r, line: p.line, started: true}
							p.display.out.Write(p.out.Bytes())
						}
						bounded = 32 << 10
					} else {
						retain = false
					}
				}
				if toolUpdate && (name == "rawInput" || name == "rawOutput") {
					// Selected fields below retain command/resource evidence, not bytes.
				} else if p.options.workerFeed && len(p.path) >= 2 && p.path[len(p.path)-2] == "update" &&
					(p.path[len(p.path)-1] == "rawInput" && (name == "code" || name == "file") ||
						p.path[len(p.path)-1] == "rawOutput" && (name == "action" || name == "exit_code" || name == "exitCode")) {
					// Retain only the bounded display fields used by native script, Task and command rows.
					bounded = 32 << 10
				} else if toolUpdate && len(p.path) > 0 && p.path[len(p.path)-1] == "rawInput" && name != "action" {
					retain = false
				} else if toolUpdate && len(p.path) > 0 && p.path[len(p.path)-1] == "rawOutput" && !slices.Contains([]string{"handle", "state", "tasks", "resource", "result"}, name) {
					retain = false
				}
				if toolUpdate && name == "content" {
					b, err = p.next()
					if err != nil {
						return err
					}
					_ = p.r.UnreadByte()
					if b == '[' {
						if p.options.workerFeed && p.path[len(p.path)-1] == "update" {
							bounded = 128 << 10
						} else {
							retain = false
						}
					}
				}
			}

			dst := p
			if retain {
				if bounded > 0 && name == "aggregatedOutput" {
					dst = p.display
				}
				if dst == p && written {
					p.write(',', true)
				} else if displayWritten {
					p.display.write(',', true)
				}
				written = written || dst == p
				displayWritten = true
				for _, c := range raw {
					dst.write(c, true)
				}
				dst.write(':', true)
			}
			threadTarget := p.options.commandOutput != nil && depth == 1 && len(p.path) == 1 && p.path[0] == "params" && name == "threadId"
			if depth == 0 && (name == "id" || name == "method") || threadTarget {
				header := &wireReader{r: p.r, line: p.line, started: true}
				if err = header.value(true, false, depth+1); err != nil {
					return err
				}
				if header.overflow {
					return ErrInvalid
				}
				raw := header.out.Bytes()
				switch name {
				case "id":
					p.header.ID = append(json.RawMessage(nil), raw...)
				case "method":
					_ = json.Unmarshal(raw, &p.header.Method)
				case "threadId":
					p.header.ThreadID = ""
					_ = json.Unmarshal(raw, &p.header.ThreadID)
				}
				for _, c := range raw {
					p.write(c, retain)
				}
			} else {
				if retain && !p.opaque && toolUpdate && name == "result" && len(p.path) > 0 && p.path[len(p.path)-1] == "rawOutput" {
					prefix, peekErr := p.next()
					if peekErr != nil {
						return peekErr
					}
					_ = p.r.UnreadByte()
					if prefix == '"' {
						if err = p.optionalString(retain, 256<<10); err != nil {
							return err
						}
						b, err = p.next()
						if err != nil {
							return err
						}
						if b == '}' {
							p.write(b, keep)
							return nil
						}
						if b != ',' {
							return ErrInvalid
						}
						continue
					}
				}
				previousOpaque := p.opaque
				p.opaque = p.opaque || slices.Contains([]string{"requestedSchema", "permissions", "availableDecisions", "questions", "_meta"}, name)
				p.path = append(p.path, name)
				nativeItem := item || !p.opaque && (name == "item" || name == "items")
				if retain && bounded > 0 && name == "aggregatedOutput" {
					err = dst.boundedCommandText(nativeItem, depth+1, bounded)
				} else if retain && bounded > 0 {
					err = p.boundedValue(nativeItem, depth+1, bounded)
				} else {
					err = p.value(retain, nativeItem, depth+1)
				}
				p.path = p.path[:len(p.path)-1]
				p.opaque = previousOpaque
				if err != nil {
					return err
				}
			}

			b, err = p.next()
			if err != nil {
				return err
			}
			if b == '}' {
				p.write(b, keep)
				return nil
			}
			if b != ',' {
				return ErrInvalid
			}
		}
	case '[':
		b, err = p.next()
		if err != nil {
			return err
		}
		if b == ']' {
			p.write(b, keep)
			return nil
		}
		_ = p.r.UnreadByte()
		for {
			if err = p.value(keep, item, depth+1); err != nil {
				return err
			}
			b, err = p.next()
			if err != nil {
				return err
			}
			p.write(b, keep)
			if b == ']' {
				return nil
			}
			if b != ',' {
				return ErrInvalid
			}
		}
	default:
		if !bytes.ContainsRune([]byte("-0123456789tfn"), rune(b)) {
			return ErrInvalid
		}
		for {
			b, err = p.r.ReadByte()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if b == ',' || b == ']' || b == '}' || b == '\n' || b == '\r' || b == ' ' || b == '\t' {
				_ = p.r.UnreadByte()
				return nil
			}
			p.write(b, keep)
		}
	}
}

// Command output is a string or null. For long logs retain a valid UTF-8
// prefix on a JSON escape boundary and drain the remainder of the original.
func (p *wireReader) boundedCommandText(item bool, depth, limit int) error {
	first, err := p.next()
	if err != nil {
		return err
	}
	if first != '"' {
		_ = p.r.UnreadByte()
		return p.boundedValue(item, depth, limit)
	}
	raw := []byte{first}
	escaped, shortened := false, false
	for {
		b, err := p.r.ReadByte()
		if err != nil {
			return err
		}
		if b < 0x20 {
			return ErrInvalid
		}
		if len(raw) < limit {
			raw = append(raw, b)
		} else {
			shortened = true
		}
		if b == '"' && !escaped {
			break
		}
		escaped = b == '\\' && !escaped
	}
	if shortened {
		// At most one rune, JSON escape, or escaped Unicode pair was cut.
		end := len(raw)
		minEnd := end - 13
		raw = append(raw, '"')
		for end >= minEnd {
			raw[end] = '"'
			if utf8.Valid(raw[:end]) && json.Valid(raw[:end+1]) {
				raw = append(raw[:end], []byte("…\"")...)
				break
			}
			end--
		}
		if end < minEnd {
			raw = []byte("null")
		}
	}
	for _, b := range raw {
		p.write(b, true)
	}
	return nil
}

// Drain oversize display payloads without holding more than the selected
// budget. Existing nested filtering still strips binary image content.
func (p *wireReader) boundedValue(item bool, depth, limit int) error {
	part := &wireReader{r: p.r, line: p.line, started: true, path: slices.Clone(p.path), limit: limit}
	if err := part.value(true, item, depth); err != nil {
		return err
	}
	raw := part.out.Bytes()
	if part.overflow {
		raw = []byte("null")
	}
	for _, b := range raw {
		p.write(b, true)
	}
	return nil
}

// Small native resource receipts remain intact. A large optional tool result
// string is drained with bounded scratch space and replaced by null.
func (p *wireReader) optionalString(keep bool, limit int) error {
	var raw []byte
	escaped, large := false, false
	for n := 0; ; n++ {
		b, err := p.r.ReadByte()
		if err != nil {
			return err
		}
		if !large {
			if len(raw) >= limit {
				large = true
				raw = nil
			} else {
				raw = append(raw, b)
			}
		}
		if n > 0 && b == '"' && !escaped {
			break
		}
		if b < 0x20 {
			return ErrInvalid
		}
		if escaped {
			escaped = false
		} else if n > 0 {
			escaped = b == '\\'
		}
	}
	if large {
		raw = []byte("null")
	}
	for _, b := range raw {
		p.write(b, keep)
	}
	return nil
}
