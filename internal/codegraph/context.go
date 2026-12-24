package codegraph

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/vitacore/vitacore/internal/memory"
)

// Definition contains a Go signature and an exact prefix of its body. A truncated
// body ends at a statement boundary and deliberately has no invented suffix.
type Definition struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Signature string `json:"signature"`
	Body      string `json:"body,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

type indexedDefinition struct {
	Definition
	Name string `json:"name"`
}

func goDefinitions(path string, data []byte) []indexedDefinition {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, path, data, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	pos := func(p token.Pos) token.Position { return fs.PositionFor(p, false) }
	var defs []indexedDefinition
	for i, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Name.Name == "_" {
			continue
		}
		start, brace, end := pos(fn.Pos()), pos(fn.Body.Pos()), pos(fn.End())
		// Different receivers can declare same-named methods on one line.
		// The SQLite lookup only has file, line and name, so omit such lines.
		if (i > 0 && pos(f.Decls[i-1].Pos()).Line == start.Line) ||
			(i+1 < len(f.Decls) && pos(f.Decls[i+1].Pos()).Line == start.Line) {
			continue
		}
		if brace.Offset-start.Offset > 512 {
			continue
		}
		// Omit rather than rewrite a function when sanitization would change it.
		// Scan the whole declaration before cutting to avoid exposing a partial key.
		raw := string(data[start.Offset:end.Offset])
		defense := memory.Defense{}
		if defense.StripInvisibleAndCDATA(raw) != raw {
			continue
		}
		if _, count := defense.RedactSecrets(raw); count != 0 {
			continue
		}
		def := Definition{File: path, Line: start.Line, Signature: strings.TrimSpace(string(data[start.Offset:brace.Offset]))}
		stop := end.Offset
		if end.Line-start.Line >= 48 || stop-start.Offset > 1800 {
			def.Truncated = true
			stop = brace.Offset
			for _, stmt := range fn.Body.List {
				last := pos(stmt.End())
				if last.Line-start.Line >= 36 || last.Offset-start.Offset > 1500 {
					break
				}
				stop = last.Offset
			}
		}
		def.Body = string(data[brace.Offset:stop])
		defs = append(defs, indexedDefinition{def, fn.Name.Name})
	}
	return defs
}
