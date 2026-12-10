package cmd

import (
	"regexp"
	"strings"
)

// secretLine matches a YAML line whose key suggests its value is a credential.
var secretLine = regexp.MustCompile(`(?i)^(\s*(?:- )?[^:#]*(?:token|secret|password|passwd|api[_-]?key|credential|private[_-]?key)[^:]*:[ \t]+)(\S.*)$`)

// secretName reports whether a var's name suggests it holds a credential.
func secretName(name string) bool {
	return secretLine.MatchString(name + ": x")
}

// maskSecrets hides credential values in a line that is about to be printed.
func maskSecrets(line string) string {
	return secretLine.ReplaceAllString(line, "${1}********")
}

// contextLines is how much unchanged text a diff keeps around a change.
const contextLines = 2

type diffLine struct {
	op   byte // ' ', '-' or '+'
	text string
}

// diffLines compares two texts line by line, by their longest common
// subsequence. Config files are small enough for the quadratic table.
func diffLines(before, after string) []diffLine {
	a := strings.Split(strings.TrimSuffix(before, "\n"), "\n")
	b := strings.Split(strings.TrimSuffix(after, "\n"), "\n")
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, diffLine{' ', a[i]})
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || common[i+1][j] >= common[i][j+1]):
			out = append(out, diffLine{'-', a[i]})
			i++
		default:
			out = append(out, diffLine{'+', b[j]})
			j++
		}
	}
	return out
}

// renderDiff shows the changed lines with a little context, secrets masked.
func renderDiff(before, after string) string {
	lines := diffLines(before, after)
	keep := make([]bool, len(lines))
	for i, line := range lines {
		if line.op == ' ' {
			continue
		}
		for j := max(0, i-contextLines); j <= min(len(lines)-1, i+contextLines); j++ {
			keep[j] = true
		}
	}
	var b strings.Builder
	skipped := false
	for i, line := range lines {
		if !keep[i] {
			skipped = true
			continue
		}
		if skipped && b.Len() > 0 {
			b.WriteString("  ...\n")
		}
		skipped = false
		b.WriteString(string(line.op) + " " + printableText(maskSecrets(strings.ReplaceAll(line.text, "\t", "    "))) + "\n")
	}
	return b.String()
}
