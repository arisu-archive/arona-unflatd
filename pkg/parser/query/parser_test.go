package query_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/arisu-archive/arona-unflatd/pkg/parser/ast"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/query"
)

func TestParserCapturesUsingDirectives(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `using System;
using FlatData;
using Cat = Domain.Category;
using GlobalCat = global::Domain.Category;
using static Other.StaticHelper;

namespace Consumer
{
	using Inner.Scope;

	public enum LocalEnum : int
	{
		None = 0
	}
}
`
	filePath := filepath.Join(dir, "Sample.cs")
	if err := os.WriteFile(filePath, []byte(src), 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}

	parser, err := query.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}

	info, err := parser.ProcessFile(context.Background(), filePath)
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}

	if info.Namespace != "Consumer" {
		t.Fatalf("Namespace = %q, want %q", info.Namespace, "Consumer")
	}

	want := []ast.UsingInfo{
		{Target: "System", InScope: false},
		{Target: "FlatData", InScope: false},
		{Alias: "Cat", Target: "Domain.Category", InScope: false},
		{Alias: "GlobalCat", Target: "global::Domain.Category", InScope: false},
		{Target: "Inner.Scope", InScope: true},
	}

	if len(info.Usings) != len(want) {
		t.Fatalf("Usings = %+v, want %+v", info.Usings, want)
	}
	for i := range want {
		if info.Usings[i] != want[i] {
			t.Errorf("Usings[%d] = %+v, want %+v", i, info.Usings[i], want[i])
		}
	}
}

func TestParserCapturesFileScopedUsingDirectives(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `using Outer;
namespace Consumer;
using Inner;

public enum LocalEnum : int { None = 0 }
`
	filePath := filepath.Join(dir, "FileScoped.cs")
	if err := os.WriteFile(filePath, []byte(src), 0o600); err != nil {
		t.Fatalf("write sample file: %v", err)
	}

	parser, err := query.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}

	info, err := parser.ProcessFile(context.Background(), filePath)
	if err != nil {
		t.Fatalf("ProcessFile: %v", err)
	}

	want := []ast.UsingInfo{
		{Target: "Outer", InScope: false},
		{Target: "Inner", InScope: true},
	}
	if len(info.Usings) != len(want) {
		t.Fatalf("Usings = %+v, want %+v", info.Usings, want)
	}
	for i := range want {
		if info.Usings[i] != want[i] {
			t.Errorf("Usings[%d] = %+v, want %+v", i, info.Usings[i], want[i])
		}
	}
}
