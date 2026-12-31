package astutil

import (
	"bytes"
	"sort"
	"strings"

	"github.com/danielgatis/go-ruby-prism/parser"

	"github.com/janstol/rails-kit/internal/prism"
	"github.com/janstol/rails-kit/internal/source"
)

// Recorder adds entries to the lists of a summary together with their locations. Create it with NewRecorder.
type Recorder struct {
	Src      []byte
	path     string // path in locations
	newlines []int  // offsets, so that a line is found without scanning the file again for each entry
}

// NewRecorder returns a Recorder for the file with the content src, shown as path in locations.
func NewRecorder(src []byte, path string) Recorder {
	newlines := make([]int, 0, bytes.Count(src, []byte("\n")))
	for i, b := range src {
		if b == '\n' {
			newlines = append(newlines, i)
		}
	}
	return Recorder{Src: src, path: path, newlines: newlines}
}

// Add appends entry to list and the lines of node to locations, so that both stay in step.
func (r Recorder) Add(list *[]string, locations *[]source.Location, entry string, node parser.Node) {
	*list = append(*list, entry)
	*locations = append(*locations, r.At(node))
}

// At returns the lines of node, including the text of heredocs that start in it.
func (r Recorder) At(node parser.Node) source.Location {
	loc := node.GetLocation()
	end := loc.StartOffset + loc.Length
	if strings.Contains(prism.Slice(r.Src, loc), "<<") {
		end = max(end, lastStringClosing(node))
	}
	return source.Location{Path: r.path, StartLine: r.line(loc.StartOffset), EndLine: r.line(end)}
}

func (r Recorder) line(offset int) int {
	return sort.SearchInts(r.newlines, offset) + 1
}

// lastStringClosing returns the largest offset at which the closing delimiter of a string in node starts, or 0. Only that of a heredoc can be after the end of node, because Prism's location of a heredoc covers just its opening.
func lastStringClosing(node parser.Node) int {
	last := 0
	var closing *parser.Location
	switch n := node.(type) {
	case nil:
		return 0
	case *parser.StringNode:
		closing = n.ClosingLoc
	case *parser.InterpolatedStringNode:
		closing = n.ClosingLoc
	case *parser.XStringNode:
		closing = &n.ClosingLoc
	case *parser.InterpolatedXStringNode:
		closing = &n.ClosingLoc
	}
	if closing != nil {
		last = closing.StartOffset
	}
	for _, child := range node.CompactChildNodes() {
		last = max(last, lastStringClosing(child))
	}
	return last
}
