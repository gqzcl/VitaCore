package kb

import (
	"fmt"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
)

type diffOpKind int

const (
	diffEqual diffOpKind = iota
	diffDelete
	diffInsert
)

type diffOp struct {
	kind diffOpKind
	line string
}

// formatVersionSnapshot renders a canonical plain-text representation of a record version for diffing.
func formatVersionSnapshot(v core.KBRecordVersion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Title: %s\n", v.Title)
	fmt.Fprintf(&b, "Category: %s\n", v.CategorySlug)
	fmt.Fprintf(&b, "Status: %s\n", v.Status)
	fmt.Fprintf(&b, "Scope: %s\n", v.ScopeDomain)
	fmt.Fprintf(&b, "Tags: %s\n", strings.Join(v.Tags, ", "))
	fmt.Fprintf(&b, "Summary: %s\n", v.Summary)
	if len(v.Metadata) > 0 && string(v.Metadata) != "{}" {
		fmt.Fprintf(&b, "Metadata: %s\n", string(v.Metadata))
	}
	b.WriteString("---\n")
	b.WriteString(v.BodyMarkdown)
	if !strings.HasSuffix(v.BodyMarkdown, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

// UnifiedDiff computes a standard line-based unified diff with 3 context lines.
func UnifiedDiff(fromLabel, toLabel, fromText, toText string) string {
	a := splitLines(fromText)
	b := splitLines(toText)
	ops := computeLCSDiff(a, b)
	return renderUnifiedDiff(fromLabel, toLabel, ops, 3)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

func computeLCSDiff(a, b []string) []diffOp {
	m, n := len(a), len(b)
	// Fallback for unusually large inputs to avoid quadratic memory spikes.
	if m*n > 2_000_000 {
		ops := make([]diffOp, 0, m+n)
		for _, line := range a {
			ops = append(ops, diffOp{kind: diffDelete, line: line})
		}
		for _, line := range b {
			ops = append(ops, diffOp{kind: diffInsert, line: line})
		}
		return ops
	}

	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	ops := make([]diffOp, 0, m+n)
	i, j := 0, 0
	for i < m && j < n {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{kind: diffEqual, line: a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, diffOp{kind: diffDelete, line: a[i]})
			i++
		default:
			ops = append(ops, diffOp{kind: diffInsert, line: b[j]})
			j++
		}
	}
	for i < m {
		ops = append(ops, diffOp{kind: diffDelete, line: a[i]})
		i++
	}
	for j < n {
		ops = append(ops, diffOp{kind: diffInsert, line: b[j]})
		j++
	}
	return ops
}

func renderUnifiedDiff(fromLabel, toLabel string, ops []diffOp, context int) string {
	hasChanges := false
	for _, op := range ops {
		if op.kind != diffEqual {
			hasChanges = true
			break
		}
	}
	if !hasChanges {
		return ""
	}

	type indexedOp struct {
		op    diffOp
		oldLn int
		newLn int
	}
	indexed := make([]indexedOp, len(ops))
	oldLn, newLn := 1, 1
	for idx, op := range ops {
		indexed[idx] = indexedOp{op: op, oldLn: oldLn, newLn: newLn}
		switch op.kind {
		case diffEqual:
			oldLn++
			newLn++
		case diffDelete:
			oldLn++
		case diffInsert:
			newLn++
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", fromLabel, toLabel)

	i := 0
	for i < len(indexed) {
		if indexed[i].op.kind == diffEqual {
			i++
			continue
		}
		start := max(0, i-context)
		end := i
		for end < len(indexed) {
			if indexed[end].op.kind != diffEqual {
				end++
				continue
			}
			// Check if another change appears within 2*context lines.
			nextChange := -1
			limit := min(len(indexed), end+2*context+1)
			for k := end; k < limit; k++ {
				if indexed[k].op.kind != diffEqual {
					nextChange = k
					break
				}
			}
			if nextChange >= 0 {
				end = nextChange + 1
				continue
			}
			end = min(len(indexed), end+context)
			break
		}

		oldStart := indexed[start].oldLn
		newStart := indexed[start].newLn
		oldCount, newCount := 0, 0
		for k := start; k < end; k++ {
			switch indexed[k].op.kind {
			case diffEqual:
				oldCount++
				newCount++
			case diffDelete:
				oldCount++
			case diffInsert:
				newCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := start; k < end; k++ {
			switch indexed[k].op.kind {
			case diffEqual:
				out.WriteString(" " + indexed[k].op.line + "\n")
			case diffDelete:
				out.WriteString("-" + indexed[k].op.line + "\n")
			case diffInsert:
				out.WriteString("+" + indexed[k].op.line + "\n")
			}
		}
		i = end
	}
	return out.String()
}
