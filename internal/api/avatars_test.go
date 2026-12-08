package api

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/dto"
)

// The API's avatar enums, the server's list and the web's pictures must agree.
func TestAvatarsAgree(t *testing.T) {
	want := strings.Join(auth.Avatars, ",")
	for _, v := range []any{dto.Profile{}, dto.ProfileCreate{}, dto.ProfileUpdate{}} {
		f, _ := reflect.TypeOf(v).FieldByName("Avatar")
		if got := f.Tag.Get("enum"); got != want {
			t.Errorf("%T avatar enum = %q, want %q", v, got, want)
		}
	}
	dir := filepath.Join("..", "..", "web", "src", "assets", "avatars")
	files, err := filepath.Glob(filepath.Join(dir, "*.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(auth.AvatarPictures) {
		t.Errorf("%d SVGs in %s, %d picture avatars", len(files), dir, len(auth.AvatarPictures))
	}
	for _, k := range auth.AvatarPictures {
		if _, err := os.Stat(filepath.Join(dir, k+".svg")); err != nil {
			t.Errorf("picture avatar %q: %v", k, err)
		}
	}
}
