package shared

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadContent(t *testing.T) {
	// The first bytes of a PNG image.
	const pngBytes = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00@\x00\x00\x00(\x08\x02\x00\x00\x00"

	tests := []struct {
		name      string
		files     map[string]string
		symlinks  map[string]string
		path      string
		stdin     string
		want      string
		wantDir   string
		wantErr   string
		wantErrIs error
	}{
		{
			name:    "a text file",
			files:   map[string]string{"signin-plan.md": "# Sign-in plan\n\n1. Register the callback URL.\n"},
			path:    "signin-plan.md",
			want:    "# Sign-in plan\n\n1. Register the callback URL.\n",
			wantDir: ".",
		},
		{
			name:    "a file in another directory",
			files:   map[string]string{"docs/signin-plan.md": "# Sign-in plan\n"},
			path:    "docs/signin-plan.md",
			want:    "# Sign-in plan\n",
			wantDir: "docs",
		},
		{
			name:    "text in any language",
			files:   map[string]string{"memo.md": "# メモ\n\nラテアートの練習。\n"},
			path:    "memo.md",
			want:    "# メモ\n\nラテアートの練習。\n",
			wantDir: ".",
		},
		{
			name:     "a symlink is followed",
			files:    map[string]string{"outside.md": "# Sign-in plan\n"},
			symlinks: map[string]string{"signin-plan.md": "outside.md"},
			path:     "signin-plan.md",
			want:     "# Sign-in plan\n",
			wantDir:  ".",
		},
		{
			name:    "standard input has no directory",
			path:    "-",
			stdin:   "# OAuth research\n",
			want:    "# OAuth research\n",
			wantDir: "",
		},
		{
			name:    "standard input is only read for -",
			files:   map[string]string{"signin-plan.md": "# Sign-in plan\n"},
			path:    "signin-plan.md",
			stdin:   "# OAuth research\n",
			want:    "# Sign-in plan\n",
			wantDir: ".",
		},
		{
			name:      "a missing file, without its path",
			path:      "missing.md",
			wantErrIs: fs.ErrNotExist,
		},
		{
			name:    "an empty file",
			files:   map[string]string{"empty.md": ""},
			path:    "empty.md",
			wantErr: "file is empty",
		},
		{
			name:    "a file with only whitespace",
			files:   map[string]string{"empty.md": "\n  \n\t\r\n"},
			path:    "empty.md",
			wantErr: "file is empty",
		},
		{
			name:    "empty standard input",
			path:    "-",
			wantErr: "input is empty",
		},
		{
			name:    "standard input with only whitespace",
			path:    "-",
			stdin:   "\n \n",
			wantErr: "input is empty",
		},
		{
			name:    "a file that isn't UTF-8",
			files:   map[string]string{"latin1.md": "caf\xe9 report\n"},
			path:    "latin1.md",
			wantErr: "file is not valid UTF-8 text",
		},
		{
			name:    "a NUL byte past the binary check's window",
			path:    "-",
			stdin:   strings.Repeat("a", 5000) + "\x00",
			wantErr: "input is not valid UTF-8 text",
		},
		{
			name:    "a binary file",
			files:   map[string]string{"signin-flow.png": pngBytes},
			path:    "signin-flow.png",
			wantErr: "binary file not supported",
		},
		{
			name:    "binary standard input",
			path:    "-",
			stdin:   pngBytes,
			wantErr: "binary input not supported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			for path, content := range tt.files {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0644))
			}
			for path, target := range tt.symlinks {
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("cannot create a symlink here: %v", err)
				}
			}
			stdin := io.NopCloser(strings.NewReader(tt.stdin))

			got, dir, err := ReadContent(tt.path, stdin)

			switch {
			case tt.wantErrIs != nil:
				require.ErrorIs(t, err, tt.wantErrIs)
				assert.NotContains(t, err.Error(), tt.path)
				return
			case tt.wantErr != "":
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantDir, dir)
		})
	}
}

func TestIsHTMLFile(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{
			name: "a .html file",
			path: "menu-prototype.html",
			want: true,
		},
		{
			name: "a .htm file",
			path: "docs/specials.htm",
			want: true,
		},
		{
			name: "any case",
			path: "MENU.HTML",
			want: true,
		},
		{
			name: "any case, for .htm too",
			path: "Specials.Htm",
			want: true,
		},
		{
			name: "a Markdown file",
			path: "signin-plan.md",
		},
		{
			name: "html elsewhere in the name",
			path: "menu.html.md",
		},
		{
			name: "another extension that ends in html",
			path: "menu.xhtml",
		},
		{
			name: "no extension",
			path: "html",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsHTMLFile(tt.path))
		})
	}
}
