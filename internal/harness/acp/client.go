package acp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type Client struct {
	input   *bufio.Scanner
	output  io.Writer
	serial  int
	Notify  func(string, json.RawMessage) error
	Request func(string, json.RawMessage) (any, error)
}
type message struct {
	Version string              `json:"jsonrpc"`
	ID      json.RawMessage     `json:"id,omitempty"`
	Method  string              `json:"method,omitempty"`
	Params  json.RawMessage     `json:"params,omitempty"`
	Result  json.RawMessage     `json:"result,omitempty"`
	Error   *struct{ Code int } `json:"error,omitempty"`
}

func New(scanner *bufio.Scanner, writer io.Writer) *Client {
	return &Client{input: scanner, output: writer}
}
func (c *Client) send(value any) error { return json.NewEncoder(c.output).Encode(value) }

func (c *Client) Call(method string, params any, result any) error {
	c.serial++
	id := c.serial
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return err
	}
	for c.input.Scan() {
		var msg message
		if err := json.Unmarshal(c.input.Bytes(), &msg); err != nil || msg.Version != "2.0" {
			return errors.New("invalid ACP frame")
		}
		if msg.Method != "" {
			if len(msg.ID) == 0 {
				if c.Notify != nil {
					if err := c.Notify(msg.Method, msg.Params); err != nil {
						return err
					}
				}
				continue
			}
			reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
			reply["error"] = map[string]any{"code": -32601, "message": "method unavailable"}
			if c.Request != nil {
				value, err := c.Request(msg.Method, msg.Params)
				if err != nil {
					return err
				}
				if value != nil {
					delete(reply, "error")
					reply["result"] = value
				}
			}
			if err := c.send(reply); err != nil {
				return err
			}
			continue
		}
		var responseID int
		if err := json.Unmarshal(msg.ID, &responseID); err != nil || responseID != id {
			return errors.New("unexpected ACP response")
		}
		if msg.Error != nil {
			return fmt.Errorf("ACP %s rejected (%d)", method, msg.Error.Code)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(msg.Result, result)
	}
	if err := c.input.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
