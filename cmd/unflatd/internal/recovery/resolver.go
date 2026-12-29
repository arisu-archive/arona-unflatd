package recovery

import (
	"fmt"
	"slices"
	"strings"

	"github.com/arisu-archive/arona-unflatd/pkg/fbs"
	"github.com/arisu-archive/arona-unflatd/pkg/parser/ast"
)

type parsedUnit struct {
	path       string
	schema     *fbs.Schema
	outputStem string
	namespace  string
	usings     []ast.UsingInfo
}

type resolvedFile struct {
	path       string
	schema     *fbs.Schema
	outputStem string
	sourceEnum string
}

type typeKey struct {
	namespace string
	name      string
}

type declaredType struct {
	unitIndex int
	namespace string
	name      string
}

type schemaResolver struct {
	units      []parsedUnit
	decls      map[typeKey][]declaredType
	namespaces map[string]struct{}
}

func newSchemaResolver(units []parsedUnit) *schemaResolver {
	resolver := &schemaResolver{
		units:      units,
		decls:      make(map[typeKey][]declaredType),
		namespaces: make(map[string]struct{}),
	}

	for idx, unit := range units {
		resolver.recordNamespacePrefixes(unit.namespace)
		for _, table := range unit.schema.Tables {
			key := typeKey{namespace: unit.namespace, name: table.Name}
			resolver.decls[key] = append(resolver.decls[key], declaredType{
				unitIndex: idx,
				namespace: unit.namespace,
				name:      table.Name,
			})
		}
		for _, enum := range unit.schema.Enums {
			key := typeKey{namespace: unit.namespace, name: enum.Name}
			resolver.decls[key] = append(resolver.decls[key], declaredType{
				unitIndex: idx,
				namespace: unit.namespace,
				name:      enum.Name,
			})
		}
	}

	return resolver
}

func (r *schemaResolver) recordNamespacePrefixes(namespace string) {
	for ns := namespace; ns != ""; {
		r.namespaces[ns] = struct{}{}
		lastDot := strings.LastIndex(ns, ".")
		if lastDot == -1 {
			break
		}
		ns = ns[:lastDot]
	}
}

func (r *schemaResolver) resolveReachable(targetNamespace, outputDir string) ([]resolvedFile, error) {
	queue := make([]int, 0)
	visited := make(map[int]bool)

	for idx, unit := range r.units {
		if unit.namespace == targetNamespace {
			visited[idx] = true
			queue = append(queue, idx)
		}
	}

	reachable := make([]int, 0, len(queue))
	for len(queue) > 0 {
		unitIdx := queue[0]
		queue = queue[1:]
		reachable = append(reachable, unitIdx)

		deps, err := r.resolveUnitFields(unitIdx)
		if err != nil {
			return nil, err
		}
		for _, depIdx := range deps {
			if !visited[depIdx] {
				visited[depIdx] = true
				queue = append(queue, depIdx)
			}
		}
	}

	slices.Sort(reachable)
	if err := r.validateCollisions(reachable, targetNamespace, outputDir); err != nil {
		return nil, err
	}

	result := make([]resolvedFile, 0, len(reachable))
	for _, unitIdx := range reachable {
		unit := r.units[unitIdx]
		sourceEnum := foreignSourceEnum(unit, targetNamespace)
		// Force the namespace to the specified namespace (go flatc requires a unified namespace).
		unit.schema.Namespace = targetNamespace
		result = append(result, resolvedFile{
			path:       unit.path,
			schema:     unit.schema,
			outputStem: unit.outputStem,
			sourceEnum: sourceEnum,
		})
	}
	return result, nil
}

func foreignSourceEnum(unit parsedUnit, targetNamespace string) string {
	if unit.namespace == "" || unit.namespace == targetNamespace {
		return ""
	}
	schema := unit.schema
	if schema == nil || len(schema.Enums) != 1 || len(schema.Tables) != 0 || len(schema.RootTypes) != 0 {
		return ""
	}
	enumName := schema.Enums[0].Name
	if enumName == "" {
		return ""
	}
	return unit.namespace + "." + enumName
}

func (r *schemaResolver) resolveUnitFields(unitIdx int) ([]int, error) {
	unit := r.units[unitIdx]
	importSet := make(map[string]struct{})
	depSet := make(map[int]struct{})

	for _, table := range unit.schema.Tables {
		for _, field := range table.Fields {
			if field.IsPrimitive() {
				continue
			}

			target, err := r.resolveFieldType(unit, field.Type)
			if err != nil {
				return nil, fmt.Errorf("%s (%s.%s): %w", unit.path, table.Name, field.Name, err)
			}

			field.Type = target.name
			field.Namespace = ""
			if target.unitIndex != unitIdx {
				importSet[r.units[target.unitIndex].outputStem] = struct{}{}
				depSet[target.unitIndex] = struct{}{}
			}
		}
	}

	imports := make([]string, 0, len(importSet))
	for imp := range importSet {
		imports = append(imports, imp)
	}
	slices.Sort(imports)
	unit.schema.Imports = imports

	deps := make([]int, 0, len(depSet))
	for depIdx := range depSet {
		deps = append(deps, depIdx)
	}
	slices.Sort(deps)
	return deps, nil
}

func (r *schemaResolver) resolveFieldType(unit parsedUnit, rawType string) (declaredType, error) {
	if rest, ok := strings.CutPrefix(rawType, "global::"); ok {
		return r.resolveExactQualified(rest, rawType)
	}
	if strings.Contains(rawType, ".") {
		return r.resolveQualified(unit, rawType)
	}
	return r.resolveUnqualified(unit, rawType)
}

func (r *schemaResolver) resolveExactQualified(qualified, originalRef string) (declaredType, error) {
	matches := r.decls[splitTypeName(qualified)]
	return r.selectUnique(matches, originalRef)
}

func (r *schemaResolver) resolveQualified(unit parsedUnit, rawType string) (declaredType, error) {
	firstSeg, remainder, _ := strings.Cut(rawType, ".")
	for _, enc := range enclosingNamespaces(unit.namespace) {
		if enc == "" {
			if target, found, err := r.resolveAlias(unit, firstSeg, remainder, false); found || err != nil {
				return target, err
			}
		}

		cand := joinNamespace(enc, firstSeg)
		_, isNS := r.namespaces[cand]
		isType := len(r.decls[typeKey{namespace: enc, name: firstSeg}]) > 0
		if isNS || isType {
			if !isNS {
				return declaredType{}, fmt.Errorf(
					"unresolved type reference %q in namespace %q",
					rawType,
					unit.namespace,
				)
			}
			return r.selectUnique(r.decls[splitTypeName(cand+"."+remainder)], rawType)
		}

		if enc == unit.namespace && unit.namespace != "" {
			if target, found, err := r.resolveAlias(unit, firstSeg, remainder, true); found || err != nil {
				return target, err
			}
		}
	}
	return declaredType{}, fmt.Errorf("unresolved type reference %q in namespace %q", rawType, unit.namespace)
}

func (r *schemaResolver) resolveUnqualified(unit parsedUnit, rawType string) (declaredType, error) {
	for _, enc := range enclosingNamespaces(unit.namespace) {
		if matches := r.decls[typeKey{namespace: enc, name: rawType}]; len(matches) > 0 {
			return r.selectUnique(matches, rawType)
		}

		if enc == unit.namespace && unit.namespace != "" {
			if target, found, err := r.resolveUsingScope(unit, rawType, true); found || err != nil {
				return target, err
			}
		}
		if enc == "" {
			if target, found, err := r.resolveUsingScope(unit, rawType, false); found || err != nil {
				return target, err
			}
		}
	}
	return declaredType{}, fmt.Errorf("unresolved type reference %q in namespace %q", rawType, unit.namespace)
}

func (r *schemaResolver) resolveUsingScope(
	unit parsedUnit,
	rawType string,
	inScope bool,
) (declaredType, bool, error) {
	if target, found, err := r.resolveAlias(unit, rawType, "", inScope); found || err != nil {
		return target, found, err
	}

	matches := r.lookupInUsings(unit, rawType, inScope)
	if len(matches) == 0 {
		return declaredType{}, false, nil
	}
	target, err := r.selectUnique(matches, rawType)
	return target, true, err
}

func (r *schemaResolver) resolveAlias(
	unit parsedUnit,
	aliasName string,
	remainder string,
	inScope bool,
) (declaredType, bool, error) {
	var aliasTargets []string
	for _, using := range unit.usings {
		if using.InScope == inScope && using.Alias == aliasName {
			aliasTargets = append(aliasTargets, using.Target)
		}
	}
	if len(aliasTargets) == 0 {
		return declaredType{}, false, nil
	}

	scopeNS := ""
	if inScope {
		scopeNS = unit.namespace
	}

	originalRef := aliasName
	if remainder != "" {
		originalRef = aliasName + "." + remainder
	}

	matches := make([]declaredType, 0, len(aliasTargets))
	for _, target := range aliasTargets {
		expanded := target
		if remainder != "" {
			expanded = target + "." + remainder
		}
		matches = appendUniqueMatches(matches, r.lookupAliasExpansion(scopeNS, expanded))
	}
	if len(matches) == 0 {
		return declaredType{}, true, fmt.Errorf(
			"unresolved aliased type reference %q in namespace %q",
			originalRef,
			unit.namespace,
		)
	}
	resolved, err := r.selectUnique(matches, originalRef)
	return resolved, true, err
}

func (r *schemaResolver) lookupAliasExpansion(scopeNS, expanded string) []declaredType {
	bound, ok := r.bindLeftmost(scopeNS, expanded)
	if !ok || bound == "" {
		return nil
	}
	return r.decls[splitTypeName(bound)]
}

func (r *schemaResolver) lookupInUsings(unit parsedUnit, typeName string, inScope bool) []declaredType {
	var matches []declaredType
	for _, using := range unit.usings {
		if using.InScope != inScope || using.Alias != "" {
			continue
		}
		resolvedNS, ok := r.resolveUsingNamespace(unit.namespace, using.Target, inScope)
		if !ok {
			continue
		}
		matches = appendUniqueMatches(matches, r.decls[typeKey{namespace: resolvedNS, name: typeName}])
	}
	return matches
}

func (r *schemaResolver) resolveUsingNamespace(unitNS, target string, inScope bool) (string, bool) {
	if rest, ok := strings.CutPrefix(target, "global::"); ok {
		return rest, true
	}
	if !inScope {
		return target, true
	}
	bound, ok := r.bindLeftmost(unitNS, target)
	if !ok {
		return target, true
	}
	if bound == "" {
		return "", false
	}
	return bound, true
}

func (r *schemaResolver) bindLeftmost(scopeNS, expr string) (string, bool) {
	if rest, ok := strings.CutPrefix(expr, "global::"); ok {
		return rest, true
	}
	firstSeg, remainder, hasDot := strings.Cut(expr, ".")
	for _, enc := range enclosingNamespaces(scopeNS) {
		cand := joinNamespace(enc, firstSeg)
		_, isNS := r.namespaces[cand]
		isType := len(r.decls[typeKey{namespace: enc, name: firstSeg}]) > 0
		if !isNS && !isType {
			continue
		}
		if !hasDot {
			return cand, true
		}
		if !isNS {
			return "", true
		}
		return cand + "." + remainder, true
	}
	return "", false
}

func (r *schemaResolver) selectUnique(matches []declaredType, originalRef string) (declaredType, error) {
	if len(matches) == 0 {
		return declaredType{}, fmt.Errorf("unresolved type reference %q", originalRef)
	}
	if len(matches) == 1 {
		return matches[0], nil
	}

	candidates := make([]string, 0, len(matches))
	for _, match := range matches {
		qualified := match.name
		if match.namespace != "" {
			qualified = match.namespace + "." + match.name
		}
		candidates = append(candidates, fmt.Sprintf("%s (%s)", qualified, r.units[match.unitIndex].path))
	}
	slices.Sort(candidates)
	return declaredType{}, fmt.Errorf(
		"ambiguous type reference %q matches: %s",
		originalRef,
		strings.Join(candidates, ", "),
	)
}

func appendUniqueMatches(dst, src []declaredType) []declaredType {
	for _, item := range src {
		if !slices.Contains(dst, item) {
			dst = append(dst, item)
		}
	}
	return dst
}

func enclosingNamespaces(namespace string) []string {
	if namespace == "" {
		return []string{""}
	}
	depth := strings.Count(namespace, ".") + 1
	scopes := make([]string, 0, depth+1)
	for ns := namespace; ns != ""; {
		scopes = append(scopes, ns)
		lastDot := strings.LastIndex(ns, ".")
		if lastDot == -1 {
			break
		}
		ns = ns[:lastDot]
	}
	return append(scopes, "")
}

func splitTypeName(qualified string) typeKey {
	lastDot := strings.LastIndex(qualified, ".")
	if lastDot == -1 {
		return typeKey{name: qualified}
	}
	return typeKey{
		namespace: qualified[:lastDot],
		name:      qualified[lastDot+1:],
	}
}

func joinNamespace(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}
