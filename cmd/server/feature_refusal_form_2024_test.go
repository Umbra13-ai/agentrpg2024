package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// A refusal is a value (owner, Dec 1, item 4; action_outcome_2024.go): every resolver of POST /api/action returns an actionOutcome, a refusal
// is made with refusedText or refusedUse, and only that value spends nothing in a fight, uses no exploration beat, closes no rest window, writes
// nothing to the log and answers 409 action_refused. Before, the server read a result's words ("Cannot ..."): a resolver that refused in another
// wording ("You've already used Action Surge", "Out of arrows!") was played as an action, its cost spent (feature action sweep, Nov 22).

// notActionRefusals: a function of an action resolver (file:function) whose done result reads like a refusal but is not one, with why.
var notActionRefusals = map[string]string{
	"items_c8_2024.go:dragonOrb": "the Dragon Orb already controlled: tells the player how to cast with it, a success",
}

// firstLiteral: the literal a text begins with (a Sprintf's format, the first operand of a concatenation).
func firstLiteral(e ast.Expr) (string, bool) {
	for {
		switch v := e.(type) {
		case *ast.ParenExpr:
			e = v.X
			continue
		case *ast.BinaryExpr:
			if v.Op == token.ADD {
				e = v.X
				continue
			}
		case *ast.CallExpr:
			if sel, ok := v.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Sprintf" && len(v.Args) > 0 {
				e = v.Args[0]
				continue
			}
		case *ast.BasicLit:
			if v.Kind == token.STRING {
				s, err := strconv.Unquote(v.Value)
				return s, err == nil
			}
		}
		return "", false
	}
}

// TestActionResolversSayRefusalsAsRefusals: no resolver gives a refusal's words as a done result. It reads every function of the server that
// returns an actionOutcome and fails on actionDone(...) whose text begins as a refusal ("Cannot ...", or refusalWording: "you have no ...",
// "you've already ...").
func TestActionResolversSayRefusalsAsRefusals(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var bad []string
	resolvers := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || fd.Type.Results == nil || len(fd.Type.Results.List) == 0 {
				continue
			}
			if id, ok := fd.Type.Results.List[0].Type.(*ast.Ident); !ok || id.Name != "actionOutcome" {
				continue
			}
			resolvers++
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok || len(c.Args) != 1 {
					return true
				}
				if id, ok := c.Fun.(*ast.Ident); !ok || id.Name != "actionDone" {
					return true
				}
				if s, ok := firstLiteral(c.Args[0]); ok && (strings.HasPrefix(s, "Cannot ") || refusalWording.MatchString(s)) &&
					notActionRefusals[file+":"+fd.Name.Name] == "" {
					bad = append(bad, file+": "+fd.Name.Name+": "+s)
				}
				return true
			})
		}
	}
	if resolvers < 80 {
		t.Errorf("read only %d functions that return an actionOutcome: the action resolvers moved?", resolvers)
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("a refusal given as a done result (use refusedText or refusedUse): %s", b)
	}
}

// TestNoRefusalReadFromItsWords: no code of the server decides that something was refused by reading its words: no "Cannot" prefix test of a
// text and no SQL that reads a stored result's words for it. A refusal is the actionOutcome's flag.
func TestNoRefusalReadFromItsWords(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var bad []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.BasicLit:
				if s, err := strconv.Unquote(v.Value); err == nil && strings.Contains(s, "'Cannot") {
					bad = append(bad, fset.Position(v.Pos()).String()+": SQL reads a result's words")
				}
			case *ast.CallExpr:
				sel, ok := v.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "strings" || strings.HasPrefix(sel.Sel.Name, "Trim") || strings.HasPrefix(sel.Sel.Name, "Replace") {
					return true // rewording a refusal's text decides nothing
				}
				for _, a := range v.Args {
					if s, ok := firstLiteral(a); ok && strings.HasPrefix(s, "Cannot") {
						bad = append(bad, fset.Position(v.Pos()).String()+": strings."+sel.Sel.Name+" reads \""+s+"\"")
					}
				}
			}
			return true
		})
	}
	for _, b := range bad {
		t.Errorf("a refusal read from its words: %s", b)
	}
}
