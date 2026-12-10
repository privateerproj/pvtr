package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// prompter asks questions on out and reads the answers from in. It takes any
// reader, so a script can pipe the answers.
type prompter struct {
	in  *bufio.Reader
	out io.Writer
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{in: bufio.NewReader(in), out: out}
}

// ask returns the trimmed answer, or fallback when it is empty. Running out of
// input is an error, so a truncated script cannot write a half-answered target.
func (p *prompter) ask(question, fallback string) (string, error) {
	if fallback != "" {
		question += " [" + fallback + "]"
	}
	if _, err := fmt.Fprintf(p.out, "%s: ", question); err != nil {
		return "", err
	}
	line, err := p.in.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", fmt.Errorf("no answer to %q: %w", question, err)
	}
	if answer := strings.TrimSpace(line); answer != "" {
		return answer, nil
	}
	return fallback, nil
}

// require asks until the answer passes check.
func (p *prompter) require(question, fallback string, check func(string) error) (string, error) {
	for {
		answer, err := p.ask(question, fallback)
		if err != nil {
			return "", err
		}
		if err := check(answer); err != nil {
			_, _ = fmt.Fprintf(p.out, "  %v\n", err)
			continue
		}
		return answer, nil
	}
}

func notEmpty(what string) func(string) error {
	return func(answer string) error {
		if answer == "" {
			return fmt.Errorf("%s is required", what)
		}
		return nil
	}
}

// choose offers installed plugins by number, and accepts a typed coordinate.
func (p *prompter) choose(question string, options []string, fallback string) (string, error) {
	for i, option := range options {
		if _, err := fmt.Fprintf(p.out, "  %d) %s\n", i+1, printableText(option)); err != nil {
			return "", err
		}
	}
	answer, err := p.require(question, fallback, func(answer string) error {
		if n, err := strconv.Atoi(answer); err == nil && (n < 1 || n > len(options)) {
			return fmt.Errorf("choose a number from 1 to %d, or type a plugin", len(options))
		}
		return notEmpty("a plugin")(answer)
	})
	if err != nil {
		return "", err
	}
	if n, err := strconv.Atoi(answer); err == nil {
		return options[n-1], nil
	}
	return answer, nil
}

func splitList(answer string) []string {
	var values []string
	for _, v := range strings.Split(answer, ",") {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	return values
}

// promptTarget asks for whatever the flags did not give. taken checks a name.
func promptTarget(p *prompter, name string, change targetChange, installed []string, taken func(string) error) (string, targetChange, error) {
	var err error
	if change.plugin == "" {
		fallback := ""
		if len(installed) == 1 {
			fallback = installed[0]
		}
		if change.plugin, err = p.choose("Plugin", installed, fallback); err != nil {
			return "", change, err
		}
	}
	if name == "" {
		if name, err = p.require("Target name", targetNameFor(change.plugin), taken); err != nil {
			return "", change, err
		}
	}
	if len(change.catalogs) == 0 {
		answer, err := p.require("Control catalogs (comma separated)", "", notEmpty("a catalog"))
		if err != nil {
			return "", change, err
		}
		change.catalogs = splitList(answer)
	}
	if len(change.applicability) == 0 {
		answer, err := p.require("Applicability (comma separated)", "", notEmpty("applicability"))
		if err != nil {
			return "", change, err
		}
		change.applicability = splitList(answer)
	}
	for {
		pair, err := p.ask("Var as key=value (empty to finish)", "")
		if err != nil {
			return "", change, err
		}
		if pair == "" {
			return name, change, nil
		}
		if key, _, ok := strings.Cut(pair, "="); !ok || strings.TrimSpace(key) == "" {
			_, _ = fmt.Fprintln(p.out, "  use key=value")
			continue
		}
		change.vars = append(change.vars, pair)
	}
}
