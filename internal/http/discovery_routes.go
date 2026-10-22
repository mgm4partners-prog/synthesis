package server

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/The-Strategy-Unit/synthesis/internal/app"
	"github.com/The-Strategy-Unit/synthesis/internal/catalogue"
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

var discoveryPath = regexp.MustCompile(`^/api/discoveries/(\d+)(?:/(investigate|confirm|reject))?$`)
var discoveryGenerationID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func discoveryError(err error) error {
	if errors.Is(err, app.ErrDiscoveryNotFound) {
		return failure(404, "DISCOVERY_NOT_FOUND", strings.TrimPrefix(err.Error(), "discovery not found: "))
	}
	if errors.Is(err, app.ErrDiscoveryState) {
		return failure(409, "DISCOVERY_NOT_REVIEWABLE", strings.TrimPrefix(err.Error(), "discovery is no longer reviewable: "))
	}
	return err
}

func (h Handler) discoveryRoute(w http.ResponseWriter, r *http.Request) (bool, error) {
	if r.URL.Path == "/api/discoveries/generate" && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		body, err := readJSONObject(r)
		if err != nil {
			return true, err
		}
		var generation *string
		if raw, found := body["generation"]; found {
			var value string
			if json.Unmarshal(raw, &value) != nil || !discoveryGenerationID.MatchString(value) {
				return true, failure(400, "INVALID_INPUT", "Invalid synthesis generation")
			}
			generation = &value
		}
		scope := "vault"
		var pageIDs []int64
		if raw, found := body["pageIds"]; found {
			scope = "seeded"
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) != nil || len(items) == 0 || len(items) > 12 {
				return true, failure(400, "INVALID_INPUT", "'pageIds' must contain 1-12 page IDs")
			}
			seen := map[int64]bool{}
			for _, item := range items {
				var value any
				if json.Unmarshal(item, &value) != nil {
					return true, failure(400, "INVALID_INPUT", "'pageIds' must contain unique positive page IDs")
				}
				var number float64
				switch v := value.(type) {
				case float64:
					number = v
				case string:
					number, err = strconv.ParseFloat(strings.TrimSpace(v), 64)
					if err != nil {
						return true, failure(400, "INVALID_INPUT", "'pageIds' must contain unique positive page IDs")
					}
				default:
					return true, failure(400, "INVALID_INPUT", "'pageIds' must contain unique positive page IDs")
				}
				if number < 1 || number > 9_007_199_254_740_991 || math.Trunc(number) != number || seen[int64(number)] {
					return true, failure(400, "INVALID_INPUT", "'pageIds' must contain unique positive page IDs")
				}
				id := int64(number)
				pageIDs = append(pageIDs, id)
				seen[id] = true
			}
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		active, err := h.activeProviders()
		if err != nil {
			return true, failure(503, "PROVIDER_UNAVAILABLE", "AI provider is unavailable")
		}
		schema, err := wiki.LoadSchema(h.Config.VaultDir)
		if err != nil {
			return true, err
		}
		result, err := app.GenerateDiscoveries(r.Context(), h.DB, pageIDs, scope, generation, active, h.ProviderClient, schema, 2000, 8)
		if err != nil {
			var service provider.ServiceError
			if errors.As(err, &service) {
				return true, failure(502, "LLM_SERVICE_ERROR", service.Error())
			}
			return true, discoveryError(err)
		}
		writeJSON(w, 200, result)
		return true, nil
	}
	if r.URL.Path == "/api/discoveries/batch" && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		body, err := readJSONObject(r)
		if err != nil {
			return true, err
		}
		var action string
		if json.Unmarshal(body["action"], &action) != nil || (action != "confirm" && action != "reject") {
			return true, failure(400, "INVALID_INPUT", "Discovery batch action must be 'confirm' or 'reject'")
		}
		var rawIDs []json.RawMessage
		if json.Unmarshal(body["ids"], &rawIDs) != nil || len(rawIDs) < 1 || len(rawIDs) > 500 {
			return true, failure(400, "INVALID_INPUT", "Discovery batch must contain 1-500 IDs")
		}
		ids := make([]int64, len(rawIDs))
		seen := make(map[int64]bool, len(rawIDs))
		for i, raw := range rawIDs {
			var value any
			if json.Unmarshal(raw, &value) != nil {
				return true, failure(400, "INVALID_INPUT", "Discovery batch IDs must be unique positive integers")
			}
			var n float64
			switch v := value.(type) {
			case float64:
				n = v
			case string:
				n, err = strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil {
					return true, failure(400, "INVALID_INPUT", "Discovery batch IDs must be unique positive integers")
				}
			default:
				return true, failure(400, "INVALID_INPUT", "Discovery batch IDs must be unique positive integers")
			}
			if n < 1 || n > 9_007_199_254_740_991 || math.Trunc(n) != n || seen[int64(n)] {
				return true, failure(400, "INVALID_INPUT", "Discovery batch IDs must be unique positive integers")
			}
			ids[i] = int64(n)
			seen[ids[i]] = true
		}
		expected := "CONFIRM " + strconv.Itoa(len(ids)) + " LINKS"
		if action == "reject" {
			expected = "REJECT " + strconv.Itoa(len(ids)) + " PROPOSALS"
		}
		var confirm string
		if json.Unmarshal(body["confirm"], &confirm) != nil || confirm != expected {
			return true, failure(400, "CONFIRMATION_REQUIRED", "Set 'confirm' to '"+expected+"' to review this exact batch")
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		result, err := app.ReviewDiscoveryBatch(r.Context(), h.DB, h.Config.VaultDir, action, ids)
		if err != nil {
			return true, discoveryError(err)
		}
		writeJSON(w, 200, result)
		return true, nil
	}
	if r.URL.Path == "/api/discoveries" && r.Method == http.MethodGet {
		params := r.URL.Query()
		paged := false
		for _, key := range []string{"q", "type", "limit", "offset"} {
			if _, found := params[key]; found {
				paged = true
			}
		}
		for _, part := range strings.Split(r.URL.RawQuery, "&") {
			key, _, _ := strings.Cut(part, "=")
			key, _ = url.QueryUnescape(key)
			if key == "q" || key == "type" || key == "limit" || key == "offset" {
				paged = true
			}
		}
		if paged {
			if len(r.URL.RawQuery) > 2048 {
				return true, failure(400, "INVALID_INPUT", "Discovery query is too long")
			}
			var err error
			params, err = url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				return true, failure(400, "INVALID_INPUT", "Invalid discovery query")
			}
			for key, values := range params {
				if len(values) != 1 || (key != "status" && key != "q" && key != "type" && key != "limit" && key != "offset") {
					return true, failure(400, "INVALID_INPUT", "Invalid discovery query parameter")
				}
			}
		}
		status := params.Get("status")
		if status == "" {
			status = "open"
		}
		if status != "open" && status != "pending" && status != "investigating" && status != "confirmed" && status != "rejected" && status != "all" {
			return true, failure(400, "INVALID_INPUT", "Invalid discovery status")
		}
		if paged {
			query := strings.TrimSpace(params.Get("q"))
			if !utf8.ValidString(query) || utf8.RuneCountInString(query) > 200 {
				return true, failure(400, "INVALID_INPUT", "Discovery filter must contain at most 200 characters")
			}
			for _, r := range query {
				if unicode.IsControl(r) {
					return true, failure(400, "INVALID_INPUT", "Discovery filter contains a control character")
				}
			}
			relationshipType := params.Get("type")
			if relationshipType == "all" {
				relationshipType = ""
			}
			if relationshipType != "" && !app.ValidDiscoveryRelationshipType(relationshipType) {
				return true, failure(400, "INVALID_INPUT", "Invalid discovery relationship type")
			}
			limit, offset := 50, 0
			if value := params.Get("limit"); value != "" {
				var err error
				limit, err = strconv.Atoi(value)
				if err != nil || limit < 1 || limit > 100 {
					return true, failure(400, "INVALID_INPUT", "Discovery limit must be 1-100")
				}
			} else if _, found := params["limit"]; found {
				return true, failure(400, "INVALID_INPUT", "Discovery limit must be 1-100")
			}
			if value := params.Get("offset"); value != "" {
				var err error
				offset, err = strconv.Atoi(value)
				if err != nil || offset < 0 || offset > 100_000 {
					return true, failure(400, "INVALID_INPUT", "Discovery offset must be 0-100000")
				}
			} else if _, found := params["offset"]; found {
				return true, failure(400, "INVALID_INPUT", "Discovery offset must be 0-100000")
			}
			page, err := app.SearchDiscoveryViews(r.Context(), h.DB, catalogue.DiscoverySearch{
				Status: status, Text: query, RelationshipType: relationshipType, Limit: limit, Offset: offset,
			})
			if err != nil {
				return true, err
			}
			writeJSON(w, 200, page)
			return true, nil
		}
		queryStatus := status
		if status == "open" || status == "all" {
			queryStatus = ""
		}
		views, err := app.ListDiscoveryViews(r.Context(), h.DB, queryStatus)
		if err != nil {
			return true, err
		}
		if status == "open" {
			filtered := views[:0]
			for _, view := range views {
				if view.Status == "pending" || view.Status == "investigating" {
					filtered = append(filtered, view)
				}
			}
			views = filtered
		}
		writeJSON(w, 200, map[string]any{"discoveries": views})
		return true, nil
	}
	match := discoveryPath.FindStringSubmatch(r.URL.Path)
	if match == nil {
		return false, nil
	}
	id, err := positivePathID(match)
	if err != nil {
		return true, failure(400, "INVALID_INPUT", "Invalid discovery ID")
	}
	if match[2] == "" && r.Method == http.MethodGet {
		view, err := app.GetDiscoveryView(r.Context(), h.DB, id)
		if err != nil {
			return true, discoveryError(err)
		}
		writeJSON(w, 200, map[string]any{"discovery": view})
		return true, nil
	}
	if (match[2] == "investigate" || match[2] == "reject") && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		status := "investigating"
		if match[2] == "reject" {
			status = "rejected"
		}
		view, err := app.ReviewDiscovery(r.Context(), h.DB, id, status)
		if err != nil {
			return true, discoveryError(err)
		}
		writeJSON(w, 200, map[string]any{"discovery": view})
		return true, nil
	}
	if match[2] == "confirm" && r.Method == http.MethodPost {
		if err := h.requireIngester(r); err != nil {
			return true, err
		}
		vaultJobGate.Lock()
		defer vaultJobGate.Unlock()
		result, err := app.ConfirmDiscovery(r.Context(), h.DB, h.Config.VaultDir, id)
		if err != nil {
			return true, discoveryError(err)
		}
		writeJSON(w, 200, map[string]any{"discovery": result.Reviewed[0], "warnings": result.Warnings})
		return true, nil
	}
	return true, failure(404, "NOT_FOUND", "Not found")
}
