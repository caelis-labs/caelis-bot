package desktop

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Read text from fixed OOXML parts only. No relationship resolution, file
// extraction, macros, formula evaluation, remote templates or linked media.
func previewOffice(f *os.File, size int64, kind string) (ArtifactPreview, error) {
	out := ArtifactPreview{Kind: "office", Size: size}
	if size > documentLimit {
		out.Truncated = true
		return out, nil
	}
	z, err := zip.NewReader(f, size)
	if err != nil || len(z.File) > 4096 {
		return ArtifactPreview{}, errLocalChatFile
	}
	parts := map[int]*zip.File{}
	for _, part := range z.File {
		index := -1
		switch kind {
		case "docx":
			if part.Name == "word/document.xml" {
				index = 1
			}
		case "xlsx":
			if part.Name == "xl/sharedStrings.xml" {
				index = 0
			} else {
				index = partIndex(part.Name, "xl/worksheets/sheet")
			}
		case "pptx":
			index = partIndex(part.Name, "ppt/slides/slide")
		}
		if index < 0 {
			continue
		}
		if parts[index] != nil || part.UncompressedSize64 > documentLimit {
			return ArtifactPreview{}, errLocalChatFile
		}
		parts[index] = part
	}
	var indexes []int
	for i := range parts {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	if len(indexes) == 0 || indexes[len(indexes)-1] == 0 {
		return ArtifactPreview{}, errLocalChatFile
	}
	var content strings.Builder
	var shared []string
	budget := int64(documentLimit)
	for _, i := range indexes {
		part := parts[i]
		budget -= int64(part.UncompressedSize64)
		if budget < 0 || content.Len() >= artifactPreviewLimit {
			out.Truncated = true
			break
		}
		if kind != "docx" && i > 0 {
			fmt.Fprintf(&content, "──── %s ────\n", strings.TrimSuffix(filepath.Base(part.Name), ".xml"))
		}
		stream, err := part.Open()
		if err != nil {
			return ArtifactPreview{}, errLocalChatFile
		}
		truncated, err := officeText(stream, &shared, &content, i == 0)
		stream.Close()
		if err != nil {
			return ArtifactPreview{}, errLocalChatFile
		}
		if truncated {
			out.Truncated = true
			break
		}
	}
	out.Text = content.String()
	if out.Text == "" && !out.Truncated {
		return ArtifactPreview{}, errLocalChatFile
	}
	return out, nil
}

func partIndex(name, prefix string) int {
	if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".xml") {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".xml"))
		if err == nil && n > 0 && name == prefix+strconv.Itoa(n)+".xml" {
			return n
		}
	}
	return -1
}

func officeText(stream io.Reader, shared *[]string, out *strings.Builder, dictionary bool) (bool, error) {
	d := xml.NewDecoder(io.LimitReader(stream, documentLimit+1))
	var entry strings.Builder
	var useShared bool
	for {
		token, err := d.Token()
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		switch node := token.(type) {
		case xml.StartElement:
			switch node.Name.Local {
			case "c":
				useShared = false
				for _, a := range node.Attr {
					if a.Name.Local == "t" {
						useShared = a.Value == "s"
					}
					if a.Name.Local == "r" && len(a.Value) <= 12 {
						out.WriteString(a.Value + " ")
					}
				}
			case "t", "v":
				var text string
				if err := d.DecodeElement(&text, &node); err != nil {
					return false, err
				}
				if dictionary {
					entry.WriteString(text)
					continue
				}
				if node.Name.Local == "v" && useShared {
					i, err := strconv.Atoi(text)
					if err != nil || i < 0 || i >= len(*shared) {
						return false, errLocalChatFile
					}
					text = (*shared)[i]
				}
				if out.Len()+len(text) > artifactPreviewLimit {
					return true, nil
				}
				out.WriteString(text)
			case "br":
				out.WriteByte('\n')
			case "tab":
				out.WriteByte('\t')
			}
		case xml.EndElement:
			switch node.Name.Local {
			case "si":
				if len(*shared) >= 100000 {
					return true, nil
				}
				*shared = append(*shared, entry.String())
				entry.Reset()
			case "p", "row":
				out.WriteByte('\n')
			case "c":
				out.WriteByte('\t')
			}
		}
		if out.Len() >= artifactPreviewLimit {
			return true, nil
		}
	}
}
