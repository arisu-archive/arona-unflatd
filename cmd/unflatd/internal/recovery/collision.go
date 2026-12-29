package recovery

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"
)

type probedOutput struct {
	unitIdx int
	info    os.FileInfo
}

func (r *schemaResolver) validateCollisions(reachable []int, targetNamespace, outputDir string) error {
	seenOutputs := make(map[string]int, len(reachable))
	seenTypes := make(map[string]int, len(reachable))
	foldedGroups := make(map[string][]int, len(reachable))
	nonASCIIUnits := make([]int, 0)

	for _, unitIdx := range reachable {
		unit := r.units[unitIdx]
		if prevIdx, exists := seenOutputs[unit.outputStem]; exists {
			prev := r.units[prevIdx]
			return fmt.Errorf(
				"output file collision for %q between %q (namespace %q) and %q (namespace %q)",
				unit.outputStem+".fbs",
				prev.path,
				prev.namespace,
				unit.path,
				unit.namespace,
			)
		}
		seenOutputs[unit.outputStem] = unitIdx

		foldedKey := strings.ToLower(unit.outputStem)
		foldedGroups[foldedKey] = append(foldedGroups[foldedKey], unitIdx)
		if hasNonASCII(unit.outputStem) {
			nonASCIIUnits = append(nonASCIIUnits, unitIdx)
		}

		if err := r.recordUnitTypes(seenTypes, unitIdx, targetNamespace); err != nil {
			return err
		}
	}

	candidates := collectAliasProbeCandidates(foldedGroups, nonASCIIUnits)
	if len(candidates) == 0 {
		return nil
	}
	return r.probeFilesystemAliases(outputDir, candidates)
}

func (r *schemaResolver) recordUnitTypes(seenTypes map[string]int, unitIdx int, targetNamespace string) error {
	unit := r.units[unitIdx]
	for _, typeName := range unitDeclaredNames(unit) {
		prevIdx, exists := seenTypes[typeName]
		if !exists {
			seenTypes[typeName] = unitIdx
			continue
		}
		if prevIdx == unitIdx {
			return fmt.Errorf(
				"flattened type name collision for %q in namespace %q within %q (%q)",
				typeName,
				targetNamespace,
				unit.path,
				unit.namespace,
			)
		}
		prev := r.units[prevIdx]
		return fmt.Errorf(
			"flattened type name collision for %q in namespace %q between %q (%q) and %q (%q)",
			typeName,
			targetNamespace,
			prev.path,
			prev.namespace,
			unit.path,
			unit.namespace,
		)
	}
	return nil
}

func collectAliasProbeCandidates(foldedGroups map[string][]int, nonASCIIUnits []int) []int {
	candidateSet := make(map[int]struct{})
	for _, group := range foldedGroups {
		if len(group) > 1 {
			for _, idx := range group {
				candidateSet[idx] = struct{}{}
			}
		}
	}
	if len(nonASCIIUnits) > 1 {
		for _, idx := range nonASCIIUnits {
			candidateSet[idx] = struct{}{}
		}
	}
	if len(candidateSet) == 0 {
		return nil
	}

	candidates := make([]int, 0, len(candidateSet))
	for idx := range candidateSet {
		candidates = append(candidates, idx)
	}
	slices.Sort(candidates)
	return candidates
}

func (r *schemaResolver) probeFilesystemAliases(outputDir string, candidates []int) error {
	probeDir, err := os.MkdirTemp(outputDir, ".unflatd-probe-*")
	if err != nil {
		return fmt.Errorf("create output collision probe directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(probeDir)
	}()

	root, err := os.OpenRoot(probeDir)
	if err != nil {
		return fmt.Errorf("open output collision probe directory: %w", err)
	}
	defer func() {
		_ = root.Close()
	}()

	const probeFilePerm = 0o600
	probed := make([]probedOutput, 0, len(candidates))
	for _, unitIdx := range candidates {
		unit := r.units[unitIdx]
		fileName := unit.outputStem + ".fbs"
		file, openErr := root.OpenFile(fileName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, probeFilePerm)
		if errors.Is(openErr, os.ErrExist) {
			prev := r.findAliasedProbedUnit(root, probed, fileName, unit.outputStem)
			return fmt.Errorf(
				"output file collision: %q (%s, namespace %q) aliases %q (%s, namespace %q) on destination filesystem",
				fileName,
				unit.path,
				unit.namespace,
				prev.outputStem+".fbs",
				prev.path,
				prev.namespace,
			)
		}
		if openErr != nil {
			return fmt.Errorf("probe output filename %q: %w", fileName, openErr)
		}

		info, statErr := file.Stat()
		closeErr := file.Close()
		if statErr != nil {
			return fmt.Errorf("stat probe file %q: %w", fileName, statErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close probe file %q: %w", fileName, closeErr)
		}
		probed = append(probed, probedOutput{unitIdx: unitIdx, info: info})
	}
	return nil
}

func (r *schemaResolver) findAliasedProbedUnit(
	root *os.Root,
	probed []probedOutput,
	fileName string,
	stem string,
) parsedUnit {
	if curInfo, err := root.Stat(fileName); err == nil {
		for _, prev := range probed {
			if os.SameFile(prev.info, curInfo) {
				return r.units[prev.unitIdx]
			}
		}
	}
	for _, prev := range probed {
		if strings.EqualFold(r.units[prev.unitIdx].outputStem, stem) {
			return r.units[prev.unitIdx]
		}
	}
	return r.units[probed[0].unitIdx]
}

func hasNonASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return true
		}
	}
	return false
}

func unitDeclaredNames(unit parsedUnit) []string {
	names := make([]string, 0, len(unit.schema.Tables)+len(unit.schema.Enums))
	for _, table := range unit.schema.Tables {
		names = append(names, table.Name)
	}
	for _, enum := range unit.schema.Enums {
		names = append(names, enum.Name)
	}
	return names
}
