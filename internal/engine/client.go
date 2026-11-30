package engine

import (
	"context"
	"encoding/json"
	"net"
	"time"
)

// Client talks to engine/dory_engine over a Unix socket.
//
// The payload is plain text. The worker, not this client, appends the Marian
// source EOS token </s> after SentencePiece pieces and caps max_decoding_length
// at about 1.5× the source piece count plus 8. A cache hit never opens the socket.
type Client struct {
	Path string
}

type wireItem struct {
	Text   string `json:"text"`
	Source string `json:"source"`
	Target string `json:"target"`
}

type wireReq struct {
	Op    string     `json:"op"`
	Items []wireItem `json:"items,omitempty"`
}

type wireResp struct {
	Op    string `json:"op"`
	Error string `json:"error"`
	Items []struct {
		Text         string `json:"text"`
		ModelVersion string `json:"model_version"`
	} `json:"items"`
	Models []string `json:"models"`
}

// Translate sends one batch. The socket is opened per call so a dead worker
// cannot leave a stale connection behind.
func (c *Client) Translate(ctx context.Context, items []Item) ([]Translation, error) {
	req := wireReq{Op: "translate"}
	for _, it := range items {
		req.Items = append(req.Items, wireItem{Text: it.Text, Source: it.Source, Target: it.Target})
	}
	var resp wireResp
	if err := c.roundTrip(ctx, req, &resp); err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, errString(resp.Error)
	}
	out := make([]Translation, len(resp.Items))
	for i, it := range resp.Items {
		out[i] = Translation{Text: it.Text, ModelVersion: it.ModelVersion}
	}
	return out, nil
}

// Ping asks which models are loaded.
func (c *Client) Ping(ctx context.Context) ([]string, error) {
	var resp wireResp
	if err := c.roundTrip(ctx, wireReq{Op: "ping"}, &resp); err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, errString(resp.Error)
	}
	return resp.Models, nil
}

func (c *Client) roundTrip(ctx context.Context, req any, resp any) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(30 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	return json.NewDecoder(conn).Decode(resp)
}

type errString string

func (e errString) Error() string { return string(e) }
