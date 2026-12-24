package codegraph

import (
	"go/ast"
	"go/parser"
	"go/token"
)

type callSite struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Name string `json:"name"`
}

// SpannerCG's SCIP edges identify a line but not a column. Match the
// referenced identifier, not the parenthesis or enclosing statement.
func goCallSites(path string, data []byte) []callSite {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, path, data, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var sites []callSite
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		expr := call.Fun
		for {
			switch x := expr.(type) {
			case *ast.IndexExpr:
				expr = x.X
			case *ast.IndexListExpr:
				expr = x.X
			case *ast.ParenExpr:
				expr = x.X
			case *ast.SelectorExpr:
				expr = x.Sel
			case *ast.Ident:
				sites = append(sites, callSite{path, fs.PositionFor(x.Pos(), false).Line, x.Name})
				return true
			default:
				return true
			}
		}
	})
	return sites
}
