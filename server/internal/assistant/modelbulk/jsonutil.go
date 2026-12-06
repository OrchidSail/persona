package modelbulk

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// forbiddenProfileFields are credential, secret, and endpoint keys that model profile and bulk endpoints never accept.
var forbiddenProfileFields = map[string]bool{
	"api_key":        true,
	"key":            true,
	"key_sealed":     true,
	"headers":        true,
	"headers_sealed": true,
	"env":            true,
	"env_sealed":     true,
	"base_url":       true,
	"token":          true,
	"secret":         true,
	"password":       true,
	"auth":           true,
	"proxy":          true,
	"no_proxy":       true,
}

// CheckForbiddenObjectKeys rejects credential or endpoint keys inside a JSON object.
func CheckForbiddenObjectKeys(obj map[string]json.RawMessage) error {
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if forbiddenProfileFields[strings.ToLower(k)] {
			return i18n.Err("assistant-model_profiles.err_forbidden_field", i18n.Args{"field": k})
		}
	}
	return nil
}

// DecodeSingleJSONObject reads at most limit bytes and decodes exactly one JSON object into dst, rejecting non-object
// values, malformed JSON, and trailing tokens.
func DecodeSingleJSONObject(w http.ResponseWriter, r *http.Request, dst any, limit int64, optional bool, checkObject func(map[string]json.RawMessage) error) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return err
	}
	if optional && len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var top map[string]json.RawMessage
	if err := dec.Decode(&top); err != nil {
		return err
	}
	if top == nil {
		return errors.New("request body must be a JSON object")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("unexpected trailing data after JSON body")
	}
	if checkObject != nil {
		if err := checkObject(top); err != nil {
			return err
		}
	}
	return json.Unmarshal(raw, dst)
}

// RequestActor identifies who triggered a model bulk/profile change from hub-set headers.
func RequestActor(r *http.Request) (kind, name string) {
	if name := strings.TrimSpace(r.Header.Get(assistantwire.DeviceNameHeader)); name != "" {
		return "device", name
	}
	return "hub", ""
}

