package shared

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode/utf8"

	gistShared "github.com/cli/cli/v2/pkg/cmd/gist/shared"
	"github.com/cli/cli/v2/pkg/cmdutil"
)

// ReadContent reads an artifact's new content from the file at path,
// following a symlink, or from stdin when path is "-". It also returns the
// directory the content's references to attached files resolve against,
// which is empty for stdin, as cmdutil.ReadMarkdownBodyFile gives it.
// Artifact content must be text, like a gist's, so binary content is refused,
// and so is content that is empty or only whitespace. Callers read every file
// before any request, so these refusals fail the whole command. The error
// doesn't name path, so a caller can say which artifact failed in its own
// words.
func ReadContent(path string, stdin io.ReadCloser) (content, dir string, err error) {
	what := "file"
	if path == "-" {
		what = "input"
	}

	content, dir, err = cmdutil.ReadMarkdownBodyFile(path, stdin)
	if err != nil {
		if pathErr, ok := errors.AsType[*fs.PathError](err); ok && pathErr.Path == path {
			return "", "", pathErr.Err
		}
		return "", "", err
	}

	if strings.TrimSpace(content) == "" {
		return "", "", fmt.Errorf("%s is empty", what)
	}
	if gistShared.IsBinaryContents([]byte(content)) {
		return "", "", fmt.Errorf("binary %s not supported", what)
	}
	if !IsText(content) {
		return "", "", fmt.Errorf("%s is not valid UTF-8 text", what)
	}
	return content, dir, nil
}

// IsText reports whether content can be saved as an artifact body: UTF-8
// without NUL bytes. JSON encoding would replace invalid UTF-8 with U+FFFD,
// silently changing what is saved.
func IsText(content string) bool {
	return utf8.ValidString(content) && !strings.ContainsRune(content, 0)
}

// IsHTMLFile reports whether path is an HTML file, which publish reads as an
// HTML document. It goes by the .html and .htm extensions, in any case.
func IsHTMLFile(path string) bool {
	ext := filepath.Ext(path)
	return strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm")
}
