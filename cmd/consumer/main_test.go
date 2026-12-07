package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// Only the Go service writes to PostgreSQL, Redis and Kafka.
func TestConsumerOnlyReads(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	for _, spec := range file.Imports {
		path := strings.Trim(spec.Path.Value, `"`)
		for _, forbidden := range []string{"pgx", "database/sql", "go-redis", "digitalwallet/internal/outbox", "digitalwallet/internal/database", "digitalwallet/internal/ledger"} {
			if strings.Contains(path, forbidden) {
				t.Errorf("the consumer imports %s, which can write", path)
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if selector, ok := n.(*ast.SelectorExpr); ok && strings.Contains(selector.Sel.Name, "Produce") {
			t.Errorf("the consumer calls %s", selector.Sel.Name)
		}
		return true
	})
}
