package shell

import (
	"bytes"
	"fmt"
	"math/rand"
	"os/exec"
	"strings"
	"testing"
)

// drawn writes what was read on one line: a word as "text", as ~pattern~ when the shell puts something in, or as ? when
// it runs something for it; an inner command between brackets, and a star after source that is not simple.
func drawn(s Source) string {
	word := func(w Word) string {
		switch {
		case w.Text != nil:
			return fmt.Sprintf("%q", *w.Text)
		case w.Pattern != nil:
			return "~" + *w.Pattern + "~"
		}
		return "?"
	}
	var commands []string
	for _, c := range s.Commands {
		var parts []string
		for _, a := range c.Assignments {
			value := ""
			if a.Value != nil {
				value = word(*a.Value)
			}
			parts = append(parts, a.Name+"="+value)
		}
		for _, w := range c.Words {
			parts = append(parts, word(w))
		}
		for _, r := range c.Redirects {
			parts = append(parts, r.Op+word(r.Target))
		}
		line := strings.Join(parts, " ")
		if c.Inner {
			line = "[" + line + "]"
		}
		commands = append(commands, line)
	}
	if !s.Simple {
		commands = append(commands, "*")
	}
	return strings.Join(commands, "; ")
}

// TestSourceIsReadAsItRuns lists every command a piece of source holds, wherever it stands, and says of each word how
// much of it is certain.
func TestSourceIsReadAsItRuns(t *testing.T) {
	for source, want := range map[string]string{
		`ls -la 'a b' "c d" e\ f`:          `"ls" "-la" "a b" "c d" "e f"`,
		`a && b || c | d; ! e`:             `"a"; "b"; "c"; "d"; "e"`,
		`rm $HOME/x *.go ~/y a~`:           `"rm" ~$HOME/x~ ~*.go~ ~~/y~ "a~"`,
		`x {a,b} {a,{b}} {1..3} {} {a}`:    `"x" ? ? ? "{}" "{a}"`,
		`x $(y 'z') ` + "`v`" + ` <(w)`:    `"x" ? ? ?; ["y" "z"]; ["v"]; ["w"]`,
		`x "$(y "$(z)")"`:                  `"x" ?; ["y" ?]; ["z"]`,
		`x ${Y:-z} ${#Y} $'a' $((1+1)) $1`: `"x" ? ? ? ? ~$1~`,
		`A=1 B= x`:                         `A="1" B= "x"`,
		`A=1 export B=2 C -x "$D"`:         `A="1" B="2" "export" "C" "-x" ~$D~`,
		`A=(1 2) A[1]=3; A+=b`:             `A= A=; A="b"`,
		`x >a 2>>b <c &>d >&2 <<<e`:        `"x" >"a" >>"b" <"c" &>"d" >&"2" <<<"e"`,
		"x <<E\n$(y)\nE":                   `"x" <<"E"; ["y"]`,
		`x $(for i in a; do y; done)`:      `"x" ?; ["y"]`,
		`> f`:                              `>"f"`,
		`(x) > f`:                          `>"f"; "x"; *`,
		`for i in a; do x; done >f`:        `>"f"; "x"; *`,
		`f() { x; }; if y; then z; fi`:     `"x"; "y"; "z"; *`,
		`x &`:                              `"x"; *`,
		"x a\\\n b":                        `"x" "a" "b"`,
		"x 'a\\\nb' \"a\\\nb\"":            `"x" "a\\\nb" "ab"`,
		`x "a\$b\c" 'a\b' "~/y" '*'`:       `"x" "a$b\\c" "a\\b" "~/y" "*"`,
		`[ -f a ] && [[ $(x) = [ab] ]]`:    `"[" "-f" "a" "]"; ["x"]; *`,
		`x [ab] a] --d=~/y`:                `"x" ~[ab]~ "a]" ~--d=~/y~`,
		``:                                 ``,
	} {
		read, err := Parse(source)
		if got := drawn(read); err != nil || got != want {
			t.Errorf("%q:\n got %s %v\nwant %s", source, got, err, want)
		}
		for _, c := range read.Commands {
			for _, w := range c.Words {
				if written := source[w.First-1 : w.Last]; w.Text != nil && !strings.ContainsAny(written, `'"\`) && written != *w.Text {
					t.Errorf("%q: %q is said to stand at %q", source, *w.Text, written)
				}
			}
		}
	}
}

// TestSourceThatReadsInTwoWaysIsRefused gives no answer where the parser and a shell would not agree on what runs.
func TestSourceThatReadsInTwoWaysIsRefused(t *testing.T) {
	for source, reason := range map[string]string{
		"echo a\\\r\ntouch x":            "carriage return",
		"echo \x00":                      "null byte",
		"echo \"$\\\n(touch x)\"":        "after a dollar sign",
		"echo >&-touch":                  "without a space",
		"echo <&-touch":                  "without a space",
		"A\\\n=b x":                      "name of an assignment",
		"coproc rm >f":                   "coprocess",
		"echo (":                         "",
		strings.Repeat("x", MaxSource+1): "128 kib",
		strings.Repeat("x ", maxWords+1): "words",
	} {
		if read, err := Parse(source); err == nil || !strings.Contains(err.Error(), reason) || len(read.Commands) != 0 {
			t.Errorf("%.40q: %v %+v", source, err, read)
		}
	}
	if read, err := Parse("echo \\"); err != nil || drawn(read) != `"echo" ?` {
		t.Errorf("a lone backslash: %v %s", err, drawn(read))
	}
}

// TestWordsAreWhatBashMakes compares random words, read as exact, with what bash makes of them.
func TestWordsAreWhatBashMakes(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	pieces := strings.Split("a|1|{|}|,|..|.|~|~/|:|=|\\|\\\n|'a b'|\"a b\"|\"\\\"\"|\"\\$\"|$X|\"$X\"|*|?|[|]|!|^|@|%|+|#|-|/|\\{|\\,|\\~|\\a|''|é|{a,b}|{1..3}|\\\\|\"\\\\\"|\"\\\n\"|'\\'", "|")
	var words, texts []string
	var script strings.Builder
	script.WriteString("X='v w'\n")
	for len(words) < 3000 {
		word := ""
		for range 1 + random.Intn(6) {
			word += pieces[random.Intn(len(pieces))]
		}
		read, err := Parse("x " + word)
		if err != nil || len(read.Commands) != 1 || len(read.Commands[0].Words) != 2 || len(read.Commands[0].Redirects) > 0 || read.Commands[0].Words[1].Text == nil {
			continue
		}
		words, texts = append(words, word), append(texts, *read.Commands[0].Words[1].Text)
		fmt.Fprintf(&script, "printf '%%s\\0' %s\nprintf '\\1'\n", word)
	}
	command := exec.CommandContext(t.Context(), "bash", "-c", script.String())
	command.Dir, command.Env = t.TempDir(), []string{"HOME=/home/x"}
	output, err := command.Output()
	made := bytes.Split(output, []byte("\x01"))
	if err != nil || len(made) != len(words)+1 {
		t.Fatalf("%v, %d answers for %d words", err, len(made)-1, len(words))
	}
	for i, word := range words {
		if string(made[i]) != texts[i]+"\x00" {
			t.Errorf("%q: read %q, bash made %q", word, texts[i], made[i])
		}
	}
}

// TestQuotedTextStaysOneWord writes text that every shell gives back as it is, also where digits would name a
// descriptor.
func TestQuotedTextStaysOneWord(t *testing.T) {
	texts := []string{"", "plain/path-1.go:2", "8080", "if", "a b", "it's", `a"b\c`, "a\nb\tc", "`x`", "$(x) $HOME", "*?[a]{b,c}", "~", "#x", "=ls", "-n", "é", "\\"}
	for _, name := range []string{"sh", "bash", "zsh"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		script := ""
		for _, text := range texts {
			quoted, err := Quote(text)
			if err != nil {
				t.Fatal(err)
			}
			script += "printf '%s\\0' " + quoted + ">&1\n"
		}
		output, err := exec.CommandContext(t.Context(), path, "-c", script).Output()
		if want := strings.Join(texts, "\x00") + "\x00"; err != nil || string(output) != want {
			t.Errorf("%s: %q %v", name, output, err)
		}
	}
	if quoted, err := Quote("plain/path-1.go:2"); quoted != "plain/path-1.go:2" || err != nil {
		t.Errorf("quoted without need: %s %v", quoted, err)
	}
	if quoted, _ := Quote("if"); quoted == "if" {
		t.Error("a word the shell knows was left bare")
	}
	if _, err := Quote("a\x00b"); err == nil {
		t.Error("a null byte was written")
	}
}
