package editor

import (
	"bytes"
	"cmp"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/fsutil"
)

type File struct {
	Path     string
	Real     string // the file the text is a copy of, if it is one
	original []byte
	stamp    time.Time
}
type Block struct {
	Language, Text string
	Message        int
	First, Last    int // the lines of its fences, counted from one
}

// Prepare creates a private editing file with a baseline for detecting saves.
func Prepare(dir, extension, text string) (*File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	f, err := os.CreateTemp(dir, "edit-*"+extension)
	if err != nil {
		return nil, err
	}
	path := f.Name()
	if _, err = f.WriteString(text); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}

	stamp := time.Unix(946684800, 0)
	if err = os.Chtimes(path, stamp, stamp); err != nil {
		return nil, err
	}
	return &File{Path: path, original: []byte(text), stamp: stamp}, nil
}

// Command builds the configured editor invocation without starting it.
func (f *File) Command(argv []string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		return nil, errors.New("editor is empty")
	}

	args := append(append([]string(nil), argv[1:]...), f.Path)
	cmd := exec.Command(argv[0], args...)
	// an editor wraith was started from may have the variable of another file
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "WRAITH_FILE=") })
	if f.Real != "" {
		cmd.Env = append(cmd.Env, "WRAITH_FILE="+f.Real)
	}
	return cmd, nil
}

// Result returns edited content and whether a successful editor exit saved the file.
func (f *File) Result(exit error) (string, bool, error) {
	if exit != nil {
		return "", false, exit
	}

	b, err := fsutil.ReadLimit(f.Path, 4<<20)
	if err != nil {
		return "", false, err
	}

	info, err := os.Stat(f.Path)
	if err != nil {
		return "", false, err
	}
	return string(b), !bytes.Equal(b, f.original) || !info.ModTime().Equal(f.stamp), nil
}

// Remove removes the temporary editing file, ignoring cleanup errors.
func (f *File) Remove() { _ = os.Remove(f.Path) }

// Suggested reports whether a block is a command the assistant suggests to run: a shell fence,
// not source in another language, data, or example output.
func (b Block) Suggested() bool { return Shell(b.Language) }

// Shell reports whether a fence language names a shell.
func Shell(language string) bool { return Extension(language) == ".sh" }

// OpenFence returns the mark and the label of a line that opens a markdown fence, and no mark for any other line.
func OpenFence(line string) (mark, label string) {
	trim := strings.TrimSpace(line)
	if indented(line) || !strings.HasPrefix(trim, "```") && !strings.HasPrefix(trim, "~~~") {
		return "", ""
	}
	label = strings.TrimLeft(trim, trim[:1])
	return trim[:len(trim)-len(label)], strings.TrimSpace(label)
}

// ClosesFence reports whether a line ends the fence that mark opened.
func ClosesFence(line, mark string) bool {
	trim := strings.TrimSpace(line)
	return !indented(line) && strings.HasPrefix(trim, mark) && strings.Trim(trim, mark[:1]+" \t") == ""
}

// indented reports whether a line stands too far in to be a fence. a tab reaches the fourth column from wherever it
// stands.
func indented(line string) bool {
	space := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	return len(space) > 3 || strings.Contains(space, "\t")
}

// FenceLanguage is the first word of a fence's label.
func FenceLanguage(label string) string {
	if words := strings.Fields(label); len(words) > 0 {
		return words[0]
	}
	return ""
}

// Blocks extracts complete markdown fences and their language labels.
func Blocks(text string) []Block {
	var out []Block
	var current Block
	var lines []string
	fence := ""

	for i, line := range strings.Split(text, "\n") {
		switch mark, label := OpenFence(line); {
		case fence == "" && mark != "":
			fence, lines = mark, nil
			current = Block{Language: cmp.Or(strings.ToLower(FenceLanguage(label)), "text"), First: i + 1}
		case fence != "" && ClosesFence(line, fence):
			current.Text, current.Last = strings.Join(lines, "\n")+"\n", i+1
			out = append(out, current)
			fence = ""
		case fence != "":
			lines = append(lines, strings.TrimSuffix(line, "\r"))
		}
	}
	return out
}

// Extension maps a code-block language to an editing-file extension. .sh is kept to what a shell runs.
func Extension(lang string) string {
	switch lang = strings.ToLower(lang); lang {
	case "sh", "bash", "shell", "zsh", "console":
		return ".sh"
	case "go", "lua", "c", "h", "cpp", "tsx", "jsx", "json", "sql", "toml", "html", "css", "java", "diff", "php", "swift",
		"xml", "dockerfile":
		return "." + lang
	case "python", "py":
		return ".py"
	case "javascript", "js":
		return ".js"
	case "typescript", "ts":
		return ".ts"
	case "rust", "rs":
		return ".rs"
	case "c++", "cc":
		return ".cpp"
	case "ruby", "rb":
		return ".rb"
	case "kotlin", "kt":
		return ".kt"
	case "yaml", "yml":
		return ".yaml"
	case "markdown", "md":
		return ".md"
	case "patch":
		return ".diff"
	default:
		return ".txt"
	}
}
