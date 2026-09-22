// Package relay is the HTTPS binding of the ACAP session for labs without MQTT.
package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/protocol"
)

// Client publishes uplink messages and uploads clips to hq-ingest.
type Client struct {
	Base string
	ID   protocol.Identity
	HTTP *http.Client
}

// Connected reports whether an HQ base URL is configured.
func (c *Client) Connected() bool { return c.Base != "" }

// Publish sends one JSON message on topic.
func (c *Client) Publish(topic string, body []byte) error {
	wrap, err := json.Marshal(struct {
		Topic string          `json:"topic"`
		Body  json.RawMessage `json:"body"`
	}{Topic: topic, Body: body})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(c.Base, "/")+"/v1/publish", bytes.NewReader(wrap))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-CN", c.ID.CN())
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("publish %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	return nil
}

// Ticket asks HQ for a short-lived PUT grant.
func (c *Client) Ticket(localID string) (protocol.UploadTicket, error) {
	buf, _ := json.Marshal(struct {
		LocalAlertID string `json:"localAlertId"`
	}{localID})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(c.Base, "/")+"/v1/tickets", bytes.NewReader(buf))
	if err != nil {
		return protocol.UploadTicket{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-CN", c.ID.CN())
	resp, err := c.http().Do(req)
	if err != nil {
		return protocol.UploadTicket{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return protocol.UploadTicket{}, fmt.Errorf("ticket %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	var tk protocol.UploadTicket
	if err := json.NewDecoder(resp.Body).Decode(&tk); err != nil {
		return protocol.UploadTicket{}, err
	}
	return tk, nil
}

// Put uploads clip bytes with the ticket.
func (c *Client) Put(tk protocol.UploadTicket, body []byte) error {
	u := tk.URL
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = strings.TrimRight(c.Base, "/") + u
	}
	if !strings.Contains(u, "?") {
		u += "?alert=" + url.QueryEscape(tk.LocalAlertID)
	}
	req, err := http.NewRequest(http.MethodPut, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-Client-CN", c.ID.CN())
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("put %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	return nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}
