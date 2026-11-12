package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type client struct {
	baseURL string
}

type configBody struct {
	Config string `json:"config"`
}

func (c *client) getConfig(ctx context.Context) (string, string, error) {
	var out configBody
	header, err := c.do(ctx, http.MethodGet, nil, nil, &out)
	if err != nil {
		return "", "", err
	}
	return out.Config, header.Get("ETag"), nil
}

func (c *client) putConfig(ctx context.Context, config, etag string) error {
	_, err := c.do(ctx, http.MethodPut, http.Header{"If-Match": {etag}}, &configBody{Config: config}, nil)
	return err
}

func (c *client) do(ctx context.Context, method string, header http.Header, in, out any) (http.Header, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/config", body)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("%s /config: %s: %s", method, resp.Status, b)
	}
	if out == nil {
		return resp.Header, nil
	}
	return resp.Header, json.NewDecoder(resp.Body).Decode(out)
}
