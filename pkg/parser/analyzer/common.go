package analyzer

import "github.com/arisu-archive/arona-unflatd/pkg/parser/ast"

func (state *ParsingState) HandleModifier(modifier string) {
	state.Modifiers = append(state.Modifiers, modifier)
}

func (state *ParsingState) HandleName(name string) {
	state.Name = name
}

func (state *ParsingState) HandleNamespace(namespace string) {
	state.Namespace = namespace
}

func (state *ParsingState) HandleUsing(using ast.UsingInfo) {
	state.Using = using
}

func (state *ParsingState) HandleInterface(name string) {
	state.StructBaseList = append(state.StructBaseList, name)
}
