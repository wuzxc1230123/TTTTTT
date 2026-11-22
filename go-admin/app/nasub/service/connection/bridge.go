package connection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go-admin/app/nasub/service/dial"
	"go-admin/app/nasub/service/newapi"
)

// dialBridge adapts a dial driver to the PoolAPI surface the business layer
// speaks (design doc pool-dialect-design.md §7): one bridge per non-new-api
// pool, and the business never learns which dialect the pool speaks.
//
// Capabilities the dialect lacks come back as dial.ErrUnsupported (a
// monitor-only pool cannot take channels; a pool without a multi-key module
// answers its multi-key calls so) — callers degrade, per the design.
type dialBridge struct {
	d *dial.Driver
}

var _ newapi.PoolAPI = dialBridge{}

func (b dialBridge) Ping(ctx context.Context) error { return b.d.Ping(ctx) }

// Status is the pool's quota-to-dollar rate. A dialect without a units probe
// (sub-api publishes none) answers dial.ErrUnsupported; Check skips its step.
func (b dialBridge) Status(ctx context.Context) (float64, error) {
	u, err := b.d.Unit(ctx)
	if err != nil {
		return 0, err
	}
	return u.QuotaPerUnit, nil
}

func (b dialBridge) Groups(ctx context.Context) ([]string, error) {
	groups, err := b.d.Groups(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.Name)
	}
	return names, nil
}

func (b dialBridge) RecentChannels(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	channels, total, err := b.d.ListChannels(ctx, page)
	if err != nil {
		return nil, 0, err
	}
	out := make([]newapi.ListedChannel, 0, len(channels))
	for _, ch := range channels {
		out = append(out, newapi.ListedChannel{Channel: toNewAPIChannel(ch)})
	}
	return out, total, nil
}

func (b dialBridge) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	ch, err := b.d.GetChannel(ctx, id)
	if err != nil {
		if errors.Is(err, dial.ErrNoChannel) {
			return newapi.Channel{}, newapi.ErrNoChannel
		}
		return newapi.Channel{}, err
	}
	return toNewAPIChannel(ch), nil
}

func (b dialBridge) CreateChannel(ctx context.Context, req newapi.CreateRequest) ([]int, error) {
	in, err := fromCreateRequest(req)
	if err != nil {
		return nil, err
	}
	return b.d.Create(ctx, in)
}

func (b dialBridge) UpdateChannel(ctx context.Context, id int, name, models, testModel string) error {
	return b.d.Update(ctx, id, name, splitModels(models), testModel)
}

// SetKey replaces the channel's key: new-api's channel PUT carries it with
// the rest; sub-api's account PUT writes the credentials object.
func (b dialBridge) SetKey(ctx context.Context, id int, key, name, models, testModel, baseURL string) error {
	return b.d.SetKey(ctx, id, key, name, splitModels(models), testModel, baseURL)
}

func (b dialBridge) DeleteChannel(ctx context.Context, id int) error {
	return b.d.DeleteChannel(ctx, id)
}

// SetStatus takes the new-api status codes the business speaks: 1 enabled,
// 2 manually disabled, 3 automatically disabled.
func (b dialBridge) SetStatus(ctx context.Context, id, status int) (bool, error) {
	st, err := statusEnum(status)
	if err != nil {
		return false, err
	}
	return b.d.SetStatus(ctx, id, st)
}

func (b dialBridge) TestChannel(ctx context.Context, id int, opts newapi.TestOptions) (bool, string, float64, error) {
	res, err := b.d.TestChannel(ctx, id, dial.TestParams{
		Model: opts.Model, EndpointType: opts.EndpointType, Stream: opts.Stream,
	})
	if err != nil {
		return false, "", 0, err
	}
	return res.OK, res.Message, res.Seconds, nil
}

// ExportLogs translates every canonical row back into the new-api log shape
// the logstore and the pages consume. The pool fields stay zero — the sync
// fills them in, exactly as the new-api client's export does.
func (b dialBridge) ExportLogs(ctx context.Context, start, end int64, fn func(newapi.Log) error) (int, time.Time, error) {
	return b.d.ExportLogs(ctx, start, end, func(l dial.Log) error {
		return fn(toNewAPILog(l))
	})
}

// SupportsLogExport follows the dialect: sub-api has no log export, so the
// sync skips it instead of failing forever.
func (b dialBridge) SupportsLogExport() bool { return b.d.SupportsLogExport() }

// multi-key management is new-api's own surface; a dialect without the
// module says so and the callers degrade.
func (b dialBridge) KeyStatuses(ctx context.Context, channelID int) ([]newapi.KeyStatus, error) {
	return nil, dial.ErrUnsupported
}

func (b dialBridge) SetKeyEnabled(ctx context.Context, channelID, index int, enabled bool) error {
	return dial.ErrUnsupported
}

// Data is new-api's raw passthrough; other dialects have no such guarantee.
func (b dialBridge) Data(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	return nil, dial.ErrUnsupported
}

// ── translations ────────────────────────────────────────────────────────

func statusEnum(status int) (dial.Status, error) {
	switch status {
	case 1:
		return dial.StatusEnabled, nil
	case 2:
		return dial.StatusDisabled, nil
	case 3:
		return dial.StatusAuto, nil
	}
	return "", fmt.Errorf("unknown pool status %d", status)
}

func statusInt(s dial.Status) int {
	switch s {
	case dial.StatusEnabled:
		return 1
	case dial.StatusAuto:
		return 3
	default:
		return 2
	}
}

func splitModels(models string) []string {
	out := []string{}
	for _, m := range strings.Split(models, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

func fromCreateRequest(req newapi.CreateRequest) (dial.CreateInput, error) {
	mode := dial.KeyMode(req.Mode)
	switch mode {
	case dial.ModeSingle, dial.ModeBatch:
	case "multi_to_single":
		mode = dial.ModeMulti
	default:
		return dial.CreateInput{}, fmt.Errorf("unknown create mode %q", req.Mode)
	}
	keys := splitLines(req.Channel.Key)
	ch := toDialChannelInput(req.Channel)
	ch.MultiKey = dial.KeyMaterial{Mode: mode, Keys: keys, KeyMode: req.MultiKeyMode}
	return dial.CreateInput{Mode: mode, MultiKeyMode: req.MultiKeyMode, Channel: ch}, nil
}

func splitLines(s string) []string {
	out := []string{}
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// toDialChannelInput folds a create body's channel fields into the canonical
// shape (the key fields are the caller's).
func toDialChannelInput(in newapi.ChannelInput) dial.Channel {
	status := dial.StatusEnabled
	switch in.Status {
	case 2:
		status = dial.StatusDisabled
	case 3:
		status = dial.StatusAuto
	}
	baseURL := in.BaseURL
	testModel := in.TestModel
	return dial.Channel{
		Type: in.Type, Name: in.Name, Status: status, Group: in.Group,
		Models: splitModels(in.Models), Priority: in.Priority, Weight: in.Weight,
		BaseURL: &baseURL, TestModel: &testModel,
	}
}

func toNewAPIChannel(ch dial.Channel) newapi.Channel {
	status := statusInt(ch.Status)
	ci, _ := json.Marshal(map[string]any{"is_multi_key": ch.MultiKey.Mode == dial.ModeMulti})
	baseURL := ""
	if ch.BaseURL != nil {
		baseURL = *ch.BaseURL
	}
	testModel := ""
	if ch.TestModel != nil {
		testModel = *ch.TestModel
	}
	autoBan := int64(0)
	if ch.AutoBan != nil && *ch.AutoBan {
		autoBan = 1
	}
	priority := ch.Priority
	weight := int64(ch.Weight)
	return newapi.Channel{
		ID: ch.ID, Type: ch.Type, Name: ch.Name, Status: status, Group: ch.Group,
		Models: strings.Join(ch.Models, ","), Priority: &priority, Weight: &weight,
		UsedQuota: ch.UsedQuota, Balance: ch.Balance, CreatedTime: ch.CreatedAt,
		TestTime: ch.TestTime, ResponseTime: ch.ResponseTime,
		BaseURL: &baseURL, TestModel: &testModel, AutoBan: &autoBan,
		ChannelInfo: ci, OtherInfo: string(ch.Extra),
	}
}

func toNewAPILog(l dial.Log) newapi.Log {
	return newapi.Log{
		ID: l.ID, CreatedAt: l.CreatedAt, Type: l.Type, ChannelID: l.ChannelID,
		ChannelName: l.ChannelName, ModelName: l.ModelName, Quota: l.Quota,
		PromptTokens: l.PromptTokens, CompletionTokens: l.CompletionTokens,
		UseTime: l.UseTime, IsStream: l.IsStream, Content: l.Content,
		Username: l.Username, TokenName: l.TokenName, IP: l.IP, Group: l.Group,
		RequestID: l.RequestID, UpstreamRequestID: l.UpstreamRequestID, Other: l.Other,
	}
}
