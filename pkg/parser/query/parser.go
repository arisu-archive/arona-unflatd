package query

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/smacker/go-tree-sitter/csharp"

	"github.com/arisu-archive/arona-unflatd/pkg/parser/ast"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/builder"

	sitter "github.com/smacker/go-tree-sitter"
)

type Parser struct {
	query *sitter.Query
}

type parsedMatch struct {
	namespace  string
	using      ast.UsingInfo
	enumNode   *sitter.Node
	enum       ast.EnumInfo
	structNode *sitter.Node
	structName string
	baseList   []string
	memberNode *sitter.Node
	field      ast.FieldInfo
	method     ast.MethodInfo
	modifiers  []string
}

type pendingMember struct {
	owner  *sitter.Node
	field  *ast.FieldInfo
	method *ast.MethodInfo
}

type scopeAncestors struct {
	namespaces []string
	types      []string
}

type structOwner struct {
	shortName string
	scopeKey  string
	baseList  []string
	fields    []*ast.FieldInfo
	methods   []*ast.MethodInfo
}

type enumOwner struct {
	name     string
	baseType string
	keys     []string
	values   []string
}

type fileParseContext struct {
	builder             *builder.ASTBuilder
	owners              []*structOwner
	ownerByNodeID       map[uintptr]*structOwner
	partialOwnerByScope map[string]*structOwner
	pendingMembers      []pendingMember
	enumOwners          []*enumOwner
	enumOwnerByNodeID   map[uintptr]*enumOwner
}

const (
	nodeTypeStructDecl       = "struct_declaration"
	nodeTypeClassDecl        = "class_declaration"
	nodeTypeInterfaceDecl    = "interface_declaration"
	nodeTypeRecordDecl       = "record_declaration"
	nodeTypeEnumDecl         = "enum_declaration"
	nodeTypeNamespaceDecl    = "namespace_declaration"
	nodeTypeFileScopedNSDecl = "file_scoped_namespace_declaration"
	nodeTypeIdentifier       = "identifier"
	nodeTypeComment          = "comment"
)

func NewParser() (*Parser, error) {
	directQuery, err := sitter.NewQuery([]byte(StructParsingQuery), csharp.GetLanguage())
	if err != nil {
		return nil, fmt.Errorf("failed to create direct query: %w", err)
	}

	return &Parser{query: directQuery}, nil
}

func (p *Parser) ProcessFile(ctx context.Context, path string) (*ast.FileInfo, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read file: %w", err)
	}

	tree, err := sitter.ParseCtx(ctx, content, csharp.GetLanguage())
	if err != nil {
		return nil, fmt.Errorf("failed to parse file: %w", err)
	}

	return p.processTree(tree, content), nil
}

func (p *Parser) processTree(rootNode *sitter.Node, content []byte) *ast.FileInfo {
	qc := sitter.NewQueryCursor()
	defer qc.Close()
	qc.Exec(p.query, rootNode)

	fc := &fileParseContext{
		builder:             builder.NewASTBuilder(),
		ownerByNodeID:       make(map[uintptr]*structOwner),
		partialOwnerByScope: make(map[string]*structOwner),
		enumOwnerByNodeID:   make(map[uintptr]*enumOwner),
	}

	for {
		match, ok := qc.NextMatch()
		if !ok {
			break
		}

		pm := p.extractMatch(match, content)
		fc.recordMatch(&pm, content)
	}

	fc.flushPendingMembers(content)
	return fc.materialize()
}

func (p *Parser) extractMatch(match *sitter.QueryMatch, content []byte) parsedMatch {
	pm := parsedMatch{
		enum: ast.EnumInfo{
			BaseType: "int",
		},
	}

	for _, capture := range match.Captures {
		captureName := p.query.CaptureNameForId(capture.Index)
		switch captureName {
		case "using_directive":
			if using, ok := parseUsingDirective(capture.Node, content); ok {
				pm.using = using
			}
		case "namespace":
			pm.namespace = namespaceNameFromNode(capture.Node, content)
		case "enum_declaration":
			pm.enumNode = capture.Node
		case "struct_name":
			pm.structName = capture.Node.Content(content)
			pm.structNode = capture.Node.Parent()
		case "interface":
			pm.baseList = append(pm.baseList, capture.Node.Content(content))
		case "modifier", "method_modifier", "enum_modifier", "field_modifier":
			pm.modifiers = append(pm.modifiers, capture.Node.Content(content))
		case "field_name":
			pm.field.Name = capture.Node.Content(content)
			pm.memberNode = capture.Node.Parent()
		case "field_type":
			pm.field.Type = capture.Node.Content(content)
		case "method_name":
			pm.method.Name = capture.Node.Content(content)
			pm.memberNode = capture.Node.Parent()
		case "method_return_type":
			pm.method.ReturnType = capture.Node.Content(content)
		case "param_name":
			pm.method.ParameterNames = append(pm.method.ParameterNames, capture.Node.Content(content))
		case "param_type":
			pm.method.ParameterTypes = append(pm.method.ParameterTypes, capture.Node.Content(content))
		case "enum_name":
			pm.enum.Name = capture.Node.Content(content)
		case "enum_base_type":
			pm.enum.BaseType = capture.Node.Content(content)
		case "enum_member_name":
			pm.enum.Keys = append(pm.enum.Keys, capture.Node.Content(content))
		case "enum_member_value":
			pm.enum.Values = append(pm.enum.Values, capture.Node.Content(content))
		default:
		}
	}

	return pm
}

func (fc *fileParseContext) recordMatch(pm *parsedMatch, content []byte) {
	switch {
	case pm.namespace != "":
		fc.builder.SetNamespace(pm.namespace)
	case pm.using.Target != "":
		fc.builder.AddUsing(pm.using)
	case pm.enum.Name != "":
		fc.recordEnum(pm)
	case pm.field.Name != "":
		if owner := enclosingStructDeclaration(pm.memberNode); owner != nil {
			fc.pendingMembers = append(fc.pendingMembers, pendingMember{
				owner: owner,
				field: &ast.FieldInfo{
					Name:      pm.field.Name,
					Type:      pm.field.Type,
					Modifiers: pm.modifiers,
				},
			})
		}
	case pm.method.Name != "":
		if owner := enclosingStructDeclaration(pm.memberNode); owner != nil {
			fc.pendingMembers = append(fc.pendingMembers, pendingMember{
				owner: owner,
				method: &ast.MethodInfo{
					Name:           pm.method.Name,
					Modifiers:      pm.modifiers,
					ReturnType:     pm.method.ReturnType,
					ParameterNames: pm.method.ParameterNames,
					ParameterTypes: pm.method.ParameterTypes,
				},
			})
		}
	case pm.structName != "" && len(pm.baseList) > 0:
		fc.recordStruct(pm, content)
	default:
	}
}

func (fc *fileParseContext) recordEnum(pm *parsedMatch) {
	if pm.enumNode == nil || pm.enumNode.Type() != nodeTypeEnumDecl {
		return
	}
	nodeID := pm.enumNode.ID()
	owner, exists := fc.enumOwnerByNodeID[nodeID]
	if !exists {
		owner = &enumOwner{
			name:     pm.enum.Name,
			baseType: pm.enum.BaseType,
		}
		fc.enumOwners = append(fc.enumOwners, owner)
		fc.enumOwnerByNodeID[nodeID] = owner
	}
	owner.keys = append(owner.keys, pm.enum.Keys...)
	owner.values = append(owner.values, pm.enum.Values...)
}

func (fc *fileParseContext) recordStruct(pm *parsedMatch, content []byte) {
	if pm.structNode == nil || pm.structNode.Type() != nodeTypeStructDecl {
		return
	}
	nodeID := pm.structNode.ID()
	owner, exists := fc.ownerByNodeID[nodeID]
	if !exists {
		owner = fc.registerStructOwner(pm.structNode, pm.structName, content)
		fc.ownerByNodeID[nodeID] = owner
	}
	owner.baseList = append(owner.baseList, pm.baseList...)
}

func (fc *fileParseContext) registerStructOwner(
	structNode *sitter.Node,
	structName string,
	content []byte,
) *structOwner {
	scopeKey := structScopeKey(structNode, content)
	isPartial := hasPartialModifier(structNode, content)
	if isPartial {
		if existing, ok := fc.partialOwnerByScope[scopeKey]; ok {
			return existing
		}
	}

	owner := &structOwner{
		shortName: normalizeCSharpIdentifier(structName),
		scopeKey:  scopeKey,
	}
	fc.owners = append(fc.owners, owner)
	if isPartial {
		fc.partialOwnerByScope[scopeKey] = owner
	}
	return owner
}

func (fc *fileParseContext) flushPendingMembers(content []byte) {
	for _, member := range fc.pendingMembers {
		owner := fc.resolveOwner(member.owner, content)
		if owner == nil {
			continue
		}
		if member.field != nil {
			owner.fields = append(owner.fields, member.field)
		}
		if member.method != nil {
			owner.methods = append(owner.methods, member.method)
		}
	}
}

func (fc *fileParseContext) resolveOwner(ownerNode *sitter.Node, content []byte) *structOwner {
	nodeID := ownerNode.ID()
	if resolved, ok := fc.ownerByNodeID[nodeID]; ok {
		return resolved
	}

	var resolved *structOwner
	if hasPartialModifier(ownerNode, content) {
		resolved = fc.partialOwnerByScope[structScopeKey(ownerNode, content)]
	}
	fc.ownerByNodeID[nodeID] = resolved
	return resolved
}

func (fc *fileParseContext) materialize() *ast.FileInfo {
	fileInfo := fc.builder.Build()
	fc.materializeStructs(fileInfo)
	fc.materializeEnums(fileInfo)
	return fileInfo
}

func (fc *fileParseContext) materializeStructs(fileInfo *ast.FileInfo) {
	nameCounts := make(map[string]int, len(fc.owners))
	scopeCounts := make(map[string]int, len(fc.owners))
	for _, owner := range fc.owners {
		nameCounts[owner.shortName]++
		scopeCounts[owner.scopeKey]++
	}

	for idx, owner := range fc.owners {
		mapKey := owner.shortName
		if nameCounts[owner.shortName] > 1 {
			mapKey = owner.scopeKey
			if scopeCounts[owner.scopeKey] > 1 {
				mapKey = fmt.Sprintf("%s#%d", owner.scopeKey, idx)
			}
		}

		fc.builder.BeginStruct(mapKey)
		for _, base := range owner.baseList {
			fc.builder.AddBaseList(base)
		}
		for _, field := range owner.fields {
			fc.builder.AddField(field)
		}
		for _, method := range owner.methods {
			fc.builder.AddMethod(method)
		}
		fileInfo.Structs[mapKey].Name = owner.shortName
	}
}

func (fc *fileParseContext) materializeEnums(fileInfo *ast.FileInfo) {
	nameCounts := make(map[string]int, len(fc.enumOwners))
	for _, owner := range fc.enumOwners {
		nameCounts[owner.name]++
	}

	for idx, owner := range fc.enumOwners {
		mapKey := owner.name
		if nameCounts[owner.name] > 1 {
			mapKey = fmt.Sprintf("enum:%s#%d", owner.name, idx)
		}

		fc.builder.AddEnum(&ast.EnumInfo{
			Name:     mapKey,
			BaseType: owner.baseType,
			Keys:     owner.keys,
			Values:   owner.values,
		})
		fileInfo.Enums[mapKey].Name = owner.name
	}
}

func enclosingStructDeclaration(node *sitter.Node) *sitter.Node {
	if node == nil {
		return nil
	}
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Type() {
		case nodeTypeStructDecl:
			return parent
		case nodeTypeClassDecl,
			nodeTypeInterfaceDecl,
			nodeTypeRecordDecl,
			nodeTypeEnumDecl:
			return nil
		default:
		}
	}
	return nil
}

func hasPartialModifier(node *sitter.Node, content []byte) bool {
	for i := range int(node.NamedChildCount()) {
		child := node.NamedChild(i)
		if child.Type() == "modifier" && child.Content(content) == "partial" {
			return true
		}
	}
	return false
}

func structScopeKey(structNode *sitter.Node, content []byte) string {
	ancestors := collectScopeAncestors(structNode, content)
	slices.Reverse(ancestors.namespaces)
	slices.Reverse(ancestors.types)
	return formatStructScopeKey(ancestors, structNode, content)
}

func formatStructScopeKey(ancestors scopeAncestors, structNode *sitter.Node, content []byte) string {
	var b strings.Builder
	b.WriteString("ns:")
	b.WriteString(strings.Join(ancestors.namespaces, "."))
	for _, seg := range ancestors.types {
		b.WriteByte('/')
		b.WriteString(seg)
	}
	b.WriteByte('/')
	b.WriteString(typeScopeSegment(structNode, content))
	return b.String()
}

func collectScopeAncestors(structNode *sitter.Node, content []byte) scopeAncestors {
	var (
		ancestors     scopeAncestors
		topLevelChild *sitter.Node
		sawFileScoped bool
	)

	for cur := structNode; cur != nil; cur = cur.Parent() {
		parent := cur.Parent()
		if parent == nil {
			break
		}
		if parent.Type() == "compilation_unit" {
			topLevelChild = cur
		}
		switch parent.Type() {
		case nodeTypeNamespaceDecl:
			if ns := nodeNamespaceName(parent, content); ns != "" {
				ancestors.namespaces = append(ancestors.namespaces, ns)
			}
		case nodeTypeFileScopedNSDecl:
			sawFileScoped = true
			if ns := nodeNamespaceName(parent, content); ns != "" {
				ancestors.namespaces = append(ancestors.namespaces, ns)
			}
		case nodeTypeStructDecl,
			nodeTypeClassDecl,
			nodeTypeInterfaceDecl,
			nodeTypeRecordDecl:
			ancestors.types = append(ancestors.types, typeScopeSegment(parent, content))
		default:
		}
	}

	if !sawFileScoped && topLevelChild != nil {
		if ns := fileScopedNamespaceFor(topLevelChild, content); ns != "" {
			ancestors.namespaces = append(ancestors.namespaces, ns)
		}
	}

	return ancestors
}

func fileScopedNamespaceFor(node *sitter.Node, content []byte) string {
	for prev := node.PrevNamedSibling(); prev != nil; prev = prev.PrevNamedSibling() {
		if prev.Type() == nodeTypeFileScopedNSDecl {
			return nodeNamespaceName(prev, content)
		}
	}
	return ""
}

func nodeNamespaceName(node *sitter.Node, content []byte) string {
	return namespaceNameFromNode(node.ChildByFieldName("name"), content)
}

func namespaceNameFromNode(nameNode *sitter.Node, content []byte) string {
	if nameNode == nil {
		return ""
	}
	var parts []string
	collectNamespaceIdentifiers(nameNode, content, &parts)
	return strings.Join(parts, ".")
}

func collectNamespaceIdentifiers(node *sitter.Node, content []byte, out *[]string) {
	if node == nil {
		return
	}
	if node.Type() == nodeTypeIdentifier {
		*out = append(*out, normalizeCSharpIdentifier(node.Content(content)))
		return
	}
	for i := range int(node.NamedChildCount()) {
		child := node.NamedChild(i)
		if child.Type() == nodeTypeComment {
			continue
		}
		collectNamespaceIdentifiers(child, content, out)
	}
}

func nodeRawName(node *sitter.Node, content []byte) string {
	nameNode := node.ChildByFieldName("name")
	if nameNode == nil {
		return ""
	}
	return nameNode.Content(content)
}

func typeScopeSegment(node *sitter.Node, content []byte) string {
	name := normalizeCSharpIdentifier(nodeRawName(node, content))
	if arity := typeParameterArity(node); arity > 0 {
		return fmt.Sprintf("%s:%s`%d", node.Type(), name, arity)
	}
	return node.Type() + ":" + name
}

func normalizeCSharpIdentifier(raw string) string {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if !strings.ContainsRune(s, '\\') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for len(s) > 0 {
		if strings.HasPrefix(s, `\u`) || strings.HasPrefix(s, `\U`) {
			if r, _, tail, err := strconv.UnquoteChar(s, 0); err == nil {
				b.WriteRune(r)
				s = tail
				continue
			}
		}
		b.WriteByte(s[0])
		s = s[1:]
	}
	return b.String()
}

func typeParameterArity(node *sitter.Node) int {
	params := node.ChildByFieldName("type_parameters")
	if params == nil {
		for i := range int(node.NamedChildCount()) {
			child := node.NamedChild(i)
			if child.Type() == "type_parameter_list" {
				params = child
				break
			}
		}
	}
	if params == nil {
		return 0
	}
	count := 0
	for i := range int(params.NamedChildCount()) {
		if params.NamedChild(i).Type() == "type_parameter" {
			count++
		}
	}
	return count
}

func parseUsingDirective(node *sitter.Node, content []byte) (ast.UsingInfo, bool) {
	var alias, target string
	for i := range int(node.ChildCount()) {
		child := node.Child(i)
		if !child.IsNamed() {
			if child.Content(content) == "static" {
				return ast.UsingInfo{}, false
			}
			continue
		}
		if node.FieldNameForChild(i) == "name" {
			alias = child.Content(content)
			continue
		}
		target = child.Content(content)
	}
	if target == "" {
		return ast.UsingInfo{}, false
	}
	return ast.UsingInfo{
		Alias:   alias,
		Target:  target,
		InScope: isUsingInNamespaceScope(node),
	}, true
}

func isUsingInNamespaceScope(node *sitter.Node) bool {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		if parent.Type() == nodeTypeNamespaceDecl {
			return true
		}
	}
	for prev := node.PrevNamedSibling(); prev != nil; prev = prev.PrevNamedSibling() {
		if prev.Type() == nodeTypeFileScopedNSDecl {
			return true
		}
	}
	return false
}
