package host

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	maxRPCLine  = 64 << 10
	maxToolText = 24 << 10
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError,omitempty"`
}

func ServeMCP(root string, input io.Reader, output io.Writer) error {
	absRoot, _, err := LoadManifest(root)
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), maxRPCLine)
	writer := bufio.NewWriter(output)
	defer writer.Flush()
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var request rpcRequest
		if err := json.Unmarshal(line, &request); err != nil {
			if err := writeRPC(writer, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}}); err != nil {
				return err
			}
			continue
		}
		if request.JSONRPC != "2.0" || request.Method == "" {
			if len(request.ID) > 0 {
				if err := writeRPC(writer, rpcResponse{JSONRPC: "2.0", ID: request.ID, Error: &rpcError{Code: -32600, Message: "invalid request"}}); err != nil {
					return err
				}
			}
			continue
		}
		result, rpcErr := handleRPC(absRoot, request)
		if len(request.ID) == 0 || string(request.ID) == "null" {
			continue
		}
		response := rpcResponse{JSONRPC: "2.0", ID: request.ID, Result: result, Error: rpcErr}
		if err := writeRPC(writer, response); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read MCP stdio: %w", err)
	}
	return writer.Flush()
}

func handleRPC(root string, request rpcRequest) (any, *rpcError) {
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(request.Params, &params); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid initialize params"}
		}
		if params.ProtocolVersion != "" && params.ProtocolVersion != "2024-11-05" {
			return nil, &rpcError{Code: -32602, Message: "unsupported protocol version; use 2024-11-05"}
		}
		return map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "lite-skill", "version": "0.1.0"},
		}, nil
	case "notifications/initialized", "notifications/cancelled":
		return nil, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []map[string]any{
			{"name": "list_files", "description": "List manifest-declared files only; never follows symlinks.", "inputSchema": objectSchema(map[string]any{})},
			{"name": "read_file", "description": "Read a bounded line range from a declared file.", "inputSchema": objectSchema(map[string]any{
				"path": map[string]any{"type": "string"}, "start_line": map[string]any{"type": "integer", "minimum": 1}, "end_line": map[string]any{"type": "integer", "minimum": 1},
			}, "path", "start_line", "end_line")},
			{"name": "show_evidence", "description": "Show a bounded evidence excerpt by manifest ID.", "inputSchema": objectSchema(map[string]any{"id": map[string]any{"type": "string"}}, "id")},
		}}, nil
	case "tools/call":
		return callTool(root, request.Params)
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found"}
	}
}

func callTool(root string, raw json.RawMessage) (any, *rpcError) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil || params.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "invalid tools/call params"}
	}
	var text string
	switch params.Name {
	case "list_files":
		var args struct{}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return asToolError(err), nil
		}
		_, manifest, err := LoadManifest(root)
		if err != nil {
			return asToolError(err), nil
		}
		data, _ := json.Marshal(manifest.Files)
		text = string(data)
	case "read_file":
		var args struct {
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return asToolError(err), nil
		}
		value, err := ReadFileLines(root, args.Path, args.StartLine, args.EndLine)
		if err != nil {
			return asToolError(err), nil
		}
		text = value
	case "show_evidence":
		var args struct {
			ID string `json:"id"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return asToolError(err), nil
		}
		value, err := ShowEvidence(root, args.ID)
		if err != nil {
			return asToolError(err), nil
		}
		text = value
	default:
		return asToolError(errors.New("tool not found")), nil
	}
	if len(text) > maxToolText {
		return asToolError(errors.New("tool result exceeds response limit")), nil
	}
	return asToolText(text), nil
}

func decodeArgs(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("arguments must contain exactly one JSON object")
	}
	return nil
}

func asToolText(value string) toolResult {
	result := toolResult{}
	result.Content = append(result.Content, struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{Type: "text", Text: value})
	return result
}

func asToolError(err error) toolResult {
	result := asToolText(err.Error())
	result.IsError = true
	return result
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	result := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		result["required"] = required
	}
	return result
}

func writeRPC(writer io.Writer, response rpcResponse) error {
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if _, err := writer.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

func ParseArgsJSON(raw json.RawMessage, target any) error {
	if len(bytes.TrimSpace(raw)) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return errors.New("arguments are required")
	}
	return decodeArgs(raw, target)
}
