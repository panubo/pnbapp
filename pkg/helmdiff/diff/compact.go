// Adapted from github.com/databus23/helm-diff under the Apache-2.0 License.
// Original copyright (c) 2017 databus23.

package diff

import (
	"fmt"
	"io"
	"strings"

	"github.com/aryann/difflib"
	"github.com/mgutz/ansi"
	"gopkg.in/yaml.v3"
)

const (
	compactContext      = 3
	compactExtraContext = 0
)

// compactLinePosition maps a diff record to the old and new file line numbers
// (1-based). A zero value means the record only exists on the other side.
type compactLinePosition struct {
	old int
	new int
}

// printCompactDiffRecords prints one report entry using compact output.
//
// Compact output (level 1) keeps three lines of context around each change and
// prints the YAML path of the change. Extra compact output (level 2 or higher)
// prints only the changed lines, without path context, and trims the body of
// deleted objects down to their identity metadata.
func printCompactDiffRecords(entry ReportEntry, level int, to io.Writer) {
	for _, ckind := range entry.SuppressedKinds {
		if ckind == entry.Kind {
			str := fmt.Sprintf("+ Changes suppressed on sensitive content of type %s\n", entry.Kind)
			_, _ = fmt.Fprint(to, ansi.Color(str, "yellow"))
			return
		}
	}

	// Additions are entirely new, so keep the whole object visible. Removals
	// keep the whole body in compact mode but are reduced to identity metadata
	// in extra compact mode.
	switch entry.ChangeType {
	case "ADD":
		printCompactRecords(entry.Diffs, to)
		return
	case "REMOVE":
		if level < 2 {
			printCompactRecords(entry.Diffs, to)
			return
		}
		printCompactRecords(metadataOnlyDiffRecords(entry.Diffs), to)
		return
	}

	context := compactContext
	showHierarchy := true
	if level >= 2 {
		context = compactExtraContext
		showHierarchy = false
	}

	positions := compactPositions(entry.Diffs)
	oldLines, newLines := compactOldNewLines(entry.Diffs)
	var oldPaths, newPaths map[int]string
	if showHierarchy {
		oldPaths = yamlLinePaths(strings.Join(oldLines, "\n"))
		newPaths = yamlLinePaths(strings.Join(newLines, "\n"))
	}

	hunks := compactHunks(entry.Diffs, context)
	for hunkIndex, hunk := range hunks {
		if hunkIndex > 0 {
			_, _ = fmt.Fprintln(to, "...")
		}
		if showHierarchy {
			printCompactHierarchy(entry.Diffs, positions, hunk, oldPaths, newPaths, to)
		}
		for i := hunk[0]; i <= hunk[1]; i++ {
			printDiffRecord(entry.Diffs[i], to)
		}
	}
}

func printCompactRecords(diffs []difflib.DiffRecord, to io.Writer) {
	for _, diff := range diffs {
		printDiffRecord(diff, to)
	}
}

// compactPositions maps every diff record to its old/new line number.
func compactPositions(diffs []difflib.DiffRecord) []compactLinePosition {
	positions := make([]compactLinePosition, len(diffs))
	oldLine, newLine := 1, 1
	for i, diff := range diffs {
		positions[i] = compactLinePosition{old: oldLine, new: newLine}
		switch diff.Delta {
		case difflib.Common:
			oldLine++
			newLine++
		case difflib.LeftOnly:
			positions[i].new = 0
			oldLine++
		case difflib.RightOnly:
			positions[i].old = 0
			newLine++
		}
	}
	return positions
}

// compactOldNewLines reconstructs the old and new line arrays from a diff.
func compactOldNewLines(diffs []difflib.DiffRecord) ([]string, []string) {
	var oldLines, newLines []string
	for _, diff := range diffs {
		switch diff.Delta {
		case difflib.Common:
			oldLines = append(oldLines, diff.Payload)
			newLines = append(newLines, diff.Payload)
		case difflib.LeftOnly:
			oldLines = append(oldLines, diff.Payload)
		case difflib.RightOnly:
			newLines = append(newLines, diff.Payload)
		}
	}
	return oldLines, newLines
}

// compactHunks returns the inclusive diff record ranges that should be printed.
func compactHunks(diffs []difflib.DiffRecord, context int) [][2]int {
	if len(diffs) == 0 {
		return nil
	}
	distances := calculateDistances(diffs)
	var hunks [][2]int
	start := -1
	for i := range diffs {
		if distances[i] <= context {
			if start == -1 {
				start = i
			}
			continue
		}
		if start != -1 {
			hunks = append(hunks, [2]int{start, i - 1})
			start = -1
		}
	}
	if start != -1 {
		hunks = append(hunks, [2]int{start, len(diffs) - 1})
	}
	return hunks
}

// printCompactHierarchy prints the YAML path leading to the first change in a
// hunk, so deeply nested changes remain understandable without their full
// ancestor context.
func printCompactHierarchy(
	diffs []difflib.DiffRecord,
	positions []compactLinePosition,
	hunk [2]int,
	oldPaths, newPaths map[int]string,
	to io.Writer,
) {
	for i := hunk[0]; i <= hunk[1]; i++ {
		var line int
		var paths map[int]string
		switch diffs[i].Delta {
		case difflib.LeftOnly:
			line, paths = positions[i].old, oldPaths
		case difflib.RightOnly:
			line, paths = positions[i].new, newPaths
		default:
			continue
		}
		if path := yamlPathForLine(paths, line); path != "" {
			_, _ = fmt.Fprintln(to, ansi.Color("@@ "+path+" @@", "cyan"))
		}
		return
	}
}

// metadataOnlyDiffRecords reduces a removed object's diff records to its
// apiVersion, kind, and metadata block.
func metadataOnlyDiffRecords(diffs []difflib.DiffRecord) []difflib.DiffRecord {
	oldLines, _ := compactOldNewLines(diffs)
	lines := metadataOnlyLines(oldLines)
	result := make([]difflib.DiffRecord, 0, len(lines))
	for _, line := range lines {
		result = append(result, difflib.DiffRecord{Delta: difflib.LeftOnly, Payload: line})
	}
	return result
}

func metadataOnlyLines(lines []string) []string {
	var result []string
	inMetadata := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if inMetadata {
				result = append(result, line)
			}
			continue
		}

		if line != strings.TrimLeft(line, " \t") { // indented: metadata body
			if inMetadata {
				result = append(result, line)
			}
			continue
		}

		if strings.HasPrefix(trimmed, "#") {
			continue
		}

		key := strings.SplitN(trimmed, ":", 2)[0]
		inMetadata = key == "metadata"
		if key == "apiVersion" || key == "kind" || key == "metadata" {
			result = append(result, line)
		}
	}
	for len(result) > 0 && strings.TrimSpace(result[len(result)-1]) == "" {
		result = result[:len(result)-1]
	}
	return result
}

// yamlLinePaths maps YAML source lines to their YAML path, e.g.
// "spec.template.spec.containers[0].image". This lets a compact hunk identify
// where in the object it belongs without printing all ancestor lines.
func yamlLinePaths(content string) map[int]string {
	paths := map[int]string{}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(content), &root); err != nil {
		return paths
	}

	var walk func(node *yaml.Node, path []string)
	walk = func(node *yaml.Node, path []string) {
		switch node.Kind {
		case yaml.DocumentNode:
			for _, child := range node.Content {
				walk(child, path)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				key := node.Content[i]
				value := node.Content[i+1]
				if key.Line > 0 {
					paths[key.Line] = joinYAMLPath(path)
				}
				walk(value, appendYAMLPath(path, key.Value))
			}
		case yaml.SequenceNode:
			for i, child := range node.Content {
				itemPath := appendYAMLPath(path, fmt.Sprintf("[%d]", i))
				if child.Line > 0 && child.Kind != yaml.MappingNode {
					paths[child.Line] = joinYAMLPath(path)
				}
				walk(child, itemPath)
			}
		case yaml.ScalarNode, yaml.AliasNode:
			if node.Line > 0 {
				paths[node.Line] = joinYAMLPath(path)
			}
		}
	}
	walk(&root, nil)
	return paths
}

func appendYAMLPath(path []string, part string) []string {
	result := make([]string, len(path)+1)
	copy(result, path)
	result[len(path)] = part
	return result
}

func joinYAMLPath(path []string) string {
	var result strings.Builder
	for _, part := range path {
		if strings.HasPrefix(part, "[") {
			result.WriteString(part)
			continue
		}
		if result.Len() > 0 {
			result.WriteByte('.')
		}
		result.WriteString(part)
	}
	return result.String()
}

// yamlPathForLine returns the path for a line, falling back to the nearest
// preceding mapped line for values that span multiple lines (block scalars).
func yamlPathForLine(paths map[int]string, line int) string {
	if path, ok := paths[line]; ok {
		return path
	}
	bestLine := 0
	bestPath := ""
	for candidate, path := range paths {
		if candidate <= line && candidate > bestLine {
			bestLine = candidate
			bestPath = path
		}
	}
	return bestPath
}
