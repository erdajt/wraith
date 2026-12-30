package outputs

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/shell"
)

// Writes lists the files a shell command names as the places it writes to. a path the shell computes is not listed,
// nor a relative one after the command changed directory. it is what the command says, not what it does: a caller
// compares the files before and after. a ~ that is not quoted stands for home, and stays when there is none.
func Writes(command, home string) []string {
	source, err := shell.Outline(command)
	if err != nil {
		return nil
	}
	var paths []string
	moved, known := false, map[string]bool{}
	add := func(path string) {
		if path == "" || path == "-" || strings.HasPrefix(path, "/dev/") || strings.HasPrefix(path, "/proc/") || known[path] {
			return
		}
		known[path] = true
		paths = append(paths, path)
	}
	named := func(word shell.Word) (string, bool) {
		text, ok := named(word)
		if ok && word.Text == nil && home != "" && (text == "~" || strings.HasPrefix(text, "~/")) {
			text = home + text[1:]
		}
		return text, ok
	}
	for _, c := range source.Commands {
		var words []string
		for _, word := range c.Words {
			text, ok := named(word)
			if !ok {
				break
			}
			words = append(words, text)
		}
		if words = program(words); len(words) > 0 {
			switch filepath.Base(words[0]) {
			case "cd", "pushd", "popd":
				moved = true
			case "tee":
				for _, word := range words[1:] {
					if !strings.HasPrefix(word, "-") {
						add(word)
					}
				}
			case "sed":
				for _, word := range edited(words[1:]) {
					add(word)
				}
			}
		}
		for _, redirect := range c.Redirects {
			target, ok := named(redirect.Target)
			if ok && slices.Contains([]string{">", ">>", "&>", "&>>", ">|"}, redirect.Op) {
				add(target)
			}
		}
	}
	if moved {
		paths = slices.DeleteFunc(paths, func(path string) bool { return !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") })
	}
	return paths
}

// named returns the text of a word that names something, as far as no variable is in it.
func named(word shell.Word) (string, bool) {
	if word.Text != nil {
		return *word.Text, true
	}
	if word.Pattern == nil || strings.Contains(*word.Pattern, "$") {
		return "", false
	}
	return *word.Pattern, true
}

// program drops what stands before the program a call runs: sudo, env with its settings and the like.
func program(words []string) []string {
	for len(words) > 1 && slices.Contains([]string{"sudo", "doas", "env", "command", "exec", "nohup", "time", "nice"}, filepath.Base(words[0])) {
		words = words[1:]
		for len(words) > 1 && (strings.HasPrefix(words[0], "-") || strings.Contains(words[0], "=")) {
			words = words[1:]
		}
	}
	return words
}

// edited lists the files a sed call changes in place: none unless it is told to with --in-place or an i among
// its short options, as in -i, -i.bak and -ni, and never its script, which is the first plain word when no -e
// or -f gave one.
func edited(arguments []string) []string {
	var files []string
	inPlace, scripted := false, false
	for i := 0; i < len(arguments); i++ {
		word := arguments[i]
		switch {
		case word == "--expression" || word == "--file":
			scripted = true
			i++
		case strings.HasPrefix(word, "--expression=") || strings.HasPrefix(word, "--file="):
			scripted = true
		case strings.HasPrefix(word, "--in-place"):
			inPlace = true
		case strings.HasPrefix(word, "--"):
		case strings.HasPrefix(word, "-") && len(word) > 1:
			switch at := strings.IndexAny(word[1:], "efi"); {
			case at < 0:
			case word[at+1] == 'i':
				inPlace = true
			default:
				scripted = true
				if at+2 == len(word) {
					i++
				}
			}
		default:
			files = append(files, word)
		}
	}
	if !inPlace {
		return nil
	}
	if !scripted && len(files) > 0 {
		files = files[1:]
	}
	return files
}
