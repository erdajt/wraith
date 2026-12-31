package editor

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEditorSaveAndQuit(t *testing.T) {
	f, err := Prepare(t.TempDir(), ".sh", "echo original\n")
	if err != nil {
		t.Fatal(err)
	}

	if _, saved, err := f.Result(nil); err != nil || saved {
		t.Fatal("quit without save was treated as save")
	}

	if err = os.Chtimes(f.Path, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}

	if _, saved, err := f.Result(nil); err != nil || !saved {
		t.Fatal("explicit unchanged write was missed")
	}

	if err = os.WriteFile(f.Path, []byte("echo edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if content, saved, err := f.Result(nil); err != nil || !saved || content != "echo edited\n" {
		t.Fatal("saved edit lost")
	}
}

func TestAFenceLeftOpenIsNoBlock(t *testing.T) {
	blocks := Blocks("text\n```bash\nprintf '%s' 'hello'\n```\n~~~python\nprint(1)\n~~~\n```sh\nunclosed")
	if len(blocks) != 2 || blocks[1].Language != "python" {
		t.Fatalf("bad blocks: %+v", blocks)
	}
}

func TestEditorArgumentsAreLiteral(t *testing.T) {
	f, err := Prepare(t.TempDir(), ".txt", "hello")
	if err != nil {
		t.Fatal(err)
	}

	c, err := f.Command([]string{"nvim", "-u", "space and $dollar"})
	if err != nil {
		t.Fatal(err)
	}

	if c.Args[2] != "space and $dollar" || c.Args[3] != f.Path {
		t.Fatalf("arguments changed: %q", c.Args)
	}
}

func TestFailedEditorResultsCannotBecomeSavedCommands(t *testing.T) {
	for _, failure := range []string{"exit", "missing", "oversized"} {
		t.Run(failure, func(t *testing.T) {
			f, err := Prepare(t.TempDir(), ".sh", "original")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Remove()
			var exit error
			switch failure {
			case "exit":
				exit = errors.New("editor failed")
				err = os.WriteFile(f.Path, []byte("edited but failed"), 0600)
			case "missing":
				err = os.Remove(f.Path)
			case "oversized":
				err = os.WriteFile(f.Path, []byte(strings.Repeat("x", (4<<20)+1)), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if text, saved, err := f.Result(exit); err == nil || saved || text != "" {
				t.Fatal("failed editor result became executable content")
			}
		})
	}
}

func TestAnEmptyEditorIsRefusedAndItsFileRemoved(t *testing.T) {
	f, err := Prepare(t.TempDir(), ".txt", "draft")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Command(nil); err == nil {
		t.Fatal("empty editor accepted")
	}
	f.Remove()
	if _, err := os.Stat(f.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary edit file remained after removal")
	}
}

func TestAFenceOpensWithTheExtensionOfItsLanguage(t *testing.T) {
	for language, extension := range map[string]string{
		"lua": ".lua", "Rust": ".rs", "C++": ".cpp", "typescript": ".ts", "tsx": ".tsx", "md": ".md", "TOML": ".toml",
		"patch": ".diff", "Dockerfile": ".dockerfile", "Bash": ".sh", "console": ".sh",
		"fish": ".txt", "powershell": ".txt", "": ".txt",
	} {
		if got := Extension(language); got != extension {
			t.Errorf("%q opens as %s", language, got)
		}
		if Shell(language) != (extension == ".sh") {
			t.Errorf("%q is taken for a shell: %t", language, Shell(language))
		}
	}
}

func TestTheEditorIsToldWhichFileATextIsACopyOf(t *testing.T) {
	t.Setenv("WRAITH_FILE", "/somewhere/else.go")
	for _, file := range []string{"/project/main file.go", ""} {
		edit := &File{Path: "/cache/edit-1.go", Real: file}
		c, err := edit.Command([]string{"sh", "-c", `printf '%s' "${WRAITH_FILE-none}"`})
		if err != nil {
			t.Fatal(err)
		}
		want := file
		if file == "" {
			want = "none"
		}
		if got, err := c.Output(); err != nil || string(got) != want {
			t.Errorf("the editor is told %q for %q: %v", got, file, err)
		}
	}
}
