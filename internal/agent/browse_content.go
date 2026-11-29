package agent

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

type browseContent struct {
	spool  *os.File
	file   File
	reader io.ReadCloser
	buffer *bufio.Reader
	starts []int64
	offset int64
	top    int
	cache  map[int][]browseRow
	rows   int
	width  int
	view   string
}

func (p *browseContent) close() {
	if p.spool != nil {
		name := p.spool.Name()
		_ = p.spool.Close()
		_ = os.Remove(name)
		p.spool = nil
	}
	if p.reader != nil {
		_ = p.reader.Close()
		p.reader = nil
		p.buffer = nil
	}
}

func (s *Agent) openBrowseContent(ctx context.Context, p *browseContent, offset int64) error {
	if p.spool != nil {
		if _, err := p.spool.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		p.buffer = bufio.NewReaderSize(p.spool, 512)
		p.offset = offset
		return nil
	}
	p.close()
	reader, err := s.openContent(ctx, p.file)
	if err != nil {
		return err
	}
	skip := offset
	if stream, ok := reader.(*fileContent); ok {
		for skip > 0 && len(stream.chunks) > 0 && skip >= stream.chunks[0].Size {
			skip -= stream.chunks[0].Size
			stream.chunks = stream.chunks[1:]
		}
	}
	if _, err := io.CopyN(io.Discard, reader, skip); err != nil {
		_ = reader.Close()
		return err
	}
	p.reader = reader
	p.buffer = bufio.NewReaderSize(reader, 512)
	p.offset = offset
	return nil
}

func browseBinary(prefix []byte) bool {
	if bytes.HasPrefix(prefix, []byte("%PDF-")) {
		return true
	}
	for len(prefix) != 0 && utf8.FullRune(prefix) {
		r, n := utf8.DecodeRune(prefix)
		if (r == utf8.RuneError && n == 1) || (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') {
			return true
		}
		prefix = prefix[n:]
	}
	return false
}

func (p *browseContent) readPage() ([]browseRow, error) {
	var rows []browseRow
	bytesPerLine := min(16, max(1, (p.width-12)/4))
	for len(rows) < p.rows {
		if p.view == "hex" {
			var data [16]byte
			n, err := io.ReadFull(p.buffer, data[:bytesPerLine])
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return nil, err
			}
			if n == 0 {
				break
			}
			label := fmt.Sprintf("%08x  % x", p.offset, data[:n])
			if p.width >= 16 {
				var ascii [16]byte
				for i, b := range data[:n] {
					ascii[i] = '.'
					if b >= ' ' && b <= '~' {
						ascii[i] = b
					}
				}
				label += strings.Repeat(" ", 3*(bytesPerLine-n)) + " |" + string(ascii[:n]) + "|"
			}
			rows = append(rows, browseRow{label: label})
			p.offset += int64(n)
			continue
		}
		var text strings.Builder
		columns, consumed := 0, 0
		for consumed < 512 {
			r, n, err := p.buffer.ReadRune()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if r == '\n' {
				consumed += n
				break
			}
			if r == '\r' {
				consumed += n
				continue
			}
			var value string
			switch {
			case r == '\t':
				value = strings.Repeat(" ", min(4, p.width))
			case unicode.IsControl(r):
				value = "·"
			default:
				value = string(r)
			}
			cells := runewidth.StringWidth(value)
			if columns > 0 && columns+cells > p.width {
				if err := p.buffer.UnreadRune(); err != nil {
					return nil, err
				}
				break
			}
			columns += cells
			consumed += n
			text.WriteString(value)
		}
		if consumed == 0 {
			break
		}
		p.offset += int64(consumed)
		rows = append(rows, browseRow{label: text.String()})
	}
	return rows, nil
}

func (s *Agent) browsePreview(ctx context.Context, v *browseVersion, view string, rows, width int) (*browsePage, error) {
	var file File
	if err := s.read(v.id, 'F', &file); err != nil {
		return nil, err
	}
	preview := &browseContent{file: file, starts: []int64{0}, rows: rows, width: max(1, width), view: view}
	if err := s.openBrowseContent(ctx, preview, 0); err != nil {
		return nil, err
	}
	if view == "" {
		prefix, err := preview.buffer.Peek(256)
		if err != nil && err != io.EOF {
			preview.close()
			return nil, err
		}
		preview.view = "text"
		if browseBinary(prefix) {
			preview.view = "hex"
		}
	}
	lines, err := preview.readPage()
	if err != nil {
		preview.close()
		return nil, err
	}
	preview.cache = map[int][]browseRow{0: lines}
	if len(lines) == preview.rows {
		preview.starts = append(preview.starts, preview.offset)
	}
	if len(lines) == 0 {
		lines = []browseRow{{label: "(empty file)"}}
	}
	return &browsePage{
		title: path.Base(v.path) + " — " + preview.view, details: v, view: preview.view,
		preview: preview, rows: lines,
	}, nil
}

// Read and retain only the pages near the viewport. Page offsets allow older
// content to be revisited without retaining the full decoded file in memory.
func (s *Agent) browsePageRows(ctx context.Context, p *browseContent, index int) ([]browseRow, error) {
	if rows, cached := p.cache[index]; cached {
		return rows, nil
	}
	if index >= len(p.starts) {
		return nil, nil
	}
	offset := p.starts[index]
	if (p.reader == nil && p.spool == nil) || p.offset != offset {
		if err := s.openBrowseContent(ctx, p, offset); err != nil {
			return nil, err
		}
	}
	rows, err := p.readPage()
	if err != nil {
		p.close()
		return nil, err
	}
	p.cache[index] = rows
	if len(rows) == p.rows && index+1 == len(p.starts) {
		p.starts = append(p.starts, p.offset)
	}
	return rows, nil
}

func (s *Agent) scrollBrowsePreview(ctx context.Context, page *browsePage, direction, visible int) error {
	p := page.preview
	top := p.top + direction
	if top < 0 {
		return nil
	}
	visible = min(visible, p.rows)
	index, first := top/p.rows, top%p.rows
	rows, err := s.browsePageRows(ctx, p, index)
	if err != nil {
		return err
	}
	if first >= len(rows) {
		return nil
	}
	window := append([]browseRow(nil), rows[first:min(len(rows), first+visible)]...)
	if len(window) < visible && len(rows) == p.rows {
		next, err := s.browsePageRows(ctx, p, index+1)
		if err != nil {
			return err
		}
		window = append(window, next[:min(len(next), visible-len(window))]...)
	}
	if direction > 0 && len(window) < visible {
		return nil
	}
	p.top = top
	page.rows = window
	for cached := range p.cache {
		if cached < index-1 || cached > index+1 {
			delete(p.cache, cached)
		}
	}
	return nil
}
