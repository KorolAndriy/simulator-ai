package publicapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/corezoid/simulator-ai/contracts"
)

// A dry run of access_rule/actor/share answers what the share would do and writes nothing
// (CE-16522). sim-api ignores a param it does not know, so a server without dryRun would make the
// share for real: the live public contract is checked before every dry run, and an answer without
// a forecast is reported as a share that may have been applied.
const (
	shareDryRunMethod = "access_rule/actor/share"
	shareDryRunParam  = "dryRun"
)

// verifyShareDryRun reads the live public contract, without a credential, and refuses a server
// whose access_rule/actor/share has no boolean dryRun.
func (c *Client) verifyShareDryRun(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.config.Origin, "/")+"/api/2.0/doc/public", nil)
	if err != nil {
		return errors.New("invalid public contract request")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("cannot verify that the server supports dryRun; no share sent")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errors.New("public contract unavailable, cannot verify dryRun; no share sent")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		return errors.New("invalid or oversized public contract; no share sent")
	}
	return checkShareDryRun(raw)
}

// checkShareDryRun accepts a public contract whose access_rule/actor/share takes a boolean dryRun.
func checkShareDryRun(raw []byte) error {
	var doc contracts.Document
	if json.Unmarshal(raw, &doc) != nil {
		return errors.New("invalid public contract; no share sent")
	}
	for _, m := range doc.Methods {
		if m.Name != shareDryRunMethod || m.Audience != "public" {
			continue
		}
		for _, p := range m.Params {
			if p.Name == shareDryRunParam && p.Schema["type"] == "boolean" {
				return nil
			}
		}
	}
	return errors.New("this server does not support dryRun on access_rule/actor/share yet; no share sent")
}

// withForecast passes a dry run's answer through when it carries the forecast. Without one the
// server did not treat the call as a dry run (a replica without dryRun behind the same origin).
func withForecast(result json.RawMessage) (json.RawMessage, error) {
	var answer struct {
		Forecast json.RawMessage `json:"forecast"`
	}
	if json.Unmarshal(result, &answer) != nil || len(answer.Forecast) == 0 || string(answer.Forecast) == "null" {
		return nil, errors.New("the server answered the dry run without a forecast: the share may have been applied, read access_rules_get before anything else")
	}
	return result, nil
}
