package settings

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// RetiredModelLedBundleKey was the read-only persona_settings preview of the model_led enablement bundle.
const RetiredModelLedBundleKey = "assistant.model_led_bundle"

// ErrModelLedBundleRetired is persona_settings' answer to any action on RetiredModelLedBundleKey.
var ErrModelLedBundleRetired = i18n.ErrEnglish("assistant-profile.model_led_bundle_retired")

// ModelLedBundleRoutes answers the retired bundle routes: GET 404 and POST 410, both model_led_retired. Neither reads
// or changes any setting.
func ModelLedBundleRoutes(handle func(string, http.HandlerFunc)) {
	handle(assistantwire.RouteModelLedBundlePreview, func(w http.ResponseWriter, _ *http.Request) {
		apierr.WriteCode(w, http.StatusNotFound, NoticeModelLedRetired, ErrModelLedBundleRetired)
	})
	handle(assistantwire.RouteModelLedBundleApply, func(w http.ResponseWriter, _ *http.Request) {
		apierr.WriteCode(w, http.StatusGone, NoticeModelLedRetired, ErrModelLedBundleRetired)
	})
}
