package attachments

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

func TestUploadAndAttachResolvesBodyFileReferencesAndAppends(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.MkdirAll("docs", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"docs/before.png", "after.png"} {
		if err := os.WriteFile(file, []byte("bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	assets := parseAssets(t, "./docs/before.png", "./after.png#After state")
	if err := Validate("![Before](before.png)", filepath.Join(root, "docs"), assets); err != nil {
		t.Fatal(err)
	}

	uploader := NewUploader(func(_ context.Context, asset UserAsset) (string, error) {
		return "https://github.com/user-attachments/assets/" + asset.Name(), nil
	})
	body, result, err := uploader.UploadAndAttach(
		context.Background(),
		"![Before](before.png)",
		filepath.Join(root, "docs"),
		assets,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := "![Before](https://github.com/user-attachments/assets/before.png)\n\n![After state](https://github.com/user-attachments/assets/after.png)"
	if body != want {
		t.Fatalf("unexpected body:\n%s\nwant:\n%s", body, want)
	}
	if result.Uploaded != 2 || result.ReplaceOperations != 1 || result.AppendOperations != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestAssetOpenRejectsChangedFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	asset := parseAssets(t, "shot.png")[0]
	if err := os.WriteFile("shot.png", []byte("different size"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := asset.Open(); err == nil || err.Error() != "shot.png changed after validation" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUploadAndAttachRewritesOnlyDestinationBytes(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	assets := parseAssets(t, "shot.png")
	uploader := NewUploader(func(_ context.Context, _ UserAsset) (string, error) {
		return "https://github.com/user-attachments/assets/shot", nil
	})

	body := `Prefix ![Alt text](shot.png "Keep title") suffix`
	got, _, err := uploader.UploadAndAttach(context.Background(), body, "", assets)
	if err != nil {
		t.Fatal(err)
	}
	want := `Prefix ![Alt text](https://github.com/user-attachments/assets/shot "Keep title") suffix`
	if got != want {
		t.Fatalf("unexpected body: %q, want %q", got, want)
	}
}

func TestUploadAndAttachDoesNotDiscoverFilesFromMarkdown(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, file := range []string{"mentioned.png", "explicit.png"} {
		if err := os.WriteFile(file, []byte("bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	assets := parseAssets(t, "explicit.png")
	uploader := NewUploader(func(_ context.Context, asset UserAsset) (string, error) {
		return "https://github.com/user-attachments/assets/" + asset.Name(), nil
	})

	body := "![Local](mentioned.png)"
	got, result, err := uploader.UploadAndAttach(context.Background(), body, "", assets)
	if err != nil {
		t.Fatal(err)
	}
	want := body + "\n\n![explicit](https://github.com/user-attachments/assets/explicit.png)"
	if got != want {
		t.Fatalf("unexpected body: %q, want %q", got, want)
	}
	if result.Uploaded != 1 {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestUploadAndAttachRendersStandaloneVideoAsPlayerURL(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("demo.mp4", []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	assets := parseAssets(t, "demo.mp4")
	uploader := NewUploader(func(_ context.Context, _ UserAsset) (string, error) {
		return "https://github.com/user-attachments/assets/demo", nil
	})

	got, _, err := uploader.UploadAndAttach(context.Background(), "![Demo](demo.mp4)", "", assets)
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://github.com/user-attachments/assets/demo"; got != want {
		t.Fatalf("unexpected body: %q, want %q", got, want)
	}
}

func parseAssets(t *testing.T, args ...string) []UserAsset {
	t.Helper()
	command := &cobra.Command{}
	flag := AddFlag(command)
	for _, arg := range args {
		if err := command.Flags().Set("attach", arg); err != nil {
			t.Fatal(err)
		}
	}
	assets, err := flag.UserAssets()
	if err != nil {
		t.Fatal(err)
	}
	return assets
}
