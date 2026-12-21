package registry

import (
	"errors"
	"fmt"
	"testing"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/assets"
)

func TestIssueClassifiesWrappedAssetErrors(t *testing.T) {
	for err, want := range map[error]string{
		assets.ErrMissing:  "PLUGIN_PACKAGE_MISSING",
		assets.ErrPackage:  "PLUGIN_PACKAGE_INVALID",
		assets.ErrIdentity: "PLUGIN_PACKAGE_IDENTITY_MISMATCH",
		assets.ErrFetch:    "PLUGIN_FETCH_FAILED",
		assets.ErrFrontend: "PLUGIN_FRONTEND_INVALID",
	} {
		if got := assetIssue(fmt.Errorf("stage: %w", err), invalidBackend); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := assetIssue(errors.New(assets.ErrMissing.Error()), invalidBackend); got != invalidBackend {
		t.Fatal("matched an error by text")
	}
}
