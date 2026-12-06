package harness

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/svyatov/handrail/internal/rule"
)

const (
	nameAgy                 = "agy"
	agyHookKey              = "handrail"
	agyEventPreInvocation   = "PreInvocation"
	agyKindOther            = "other"
	agyKindNetwork          = "network"
	agyKindMCP              = "mcp"
	agyKindAgent            = "agent"
	agyPathField            = "path"
	agyContentField         = "content"
	agyRemovedField         = "removed_content"
	agyUnreadableField      = "unreadable"
	agyModelField           = "model"
	agyAgentTypeField       = "agent_type"
	agyAgentPromptField     = "agent_prompt"
	agyServerField          = "server"
	agyEditTool             = "edit_file"
	agyWriteTool            = "write_file"
	agyReadTool             = "read_file"
	agyRunTool              = "run_command"
	agySearchWebTool        = "search_web"
	agyCallMCPTool          = "call_mcp_tool"
	agyListResourcesTool    = "list_resources"
	agyReadResourceTool     = "read_resource"
	agyInvokeSubagentTool   = "invoke_subagent"
	agyDecisionAllow        = "allow"
	agyDecisionDeny         = "deny"
	agyDecisionForceAsk     = "force_ask"
	agyDecisionContinue     = "continue"
	agyTerminate            = "terminate"
	agyReasonUserCanceled   = "USER_CANCELED"
	agyReasonTerminalCustom = "TERMINAL_CUSTOM_HOOK"
)

var (
	errToolCallNotAnObject = errors.New("toolCall is not an object")
	errArgsNotAnObject     = errors.New("toolCall.args is not an object")
)

// agyEnvelope is an Antigravity camelCase hook payload decoded untyped.
type agyEnvelope struct {
	fields   map[string]any
	toolCall map[string]any
	args     map[string]any
	cwd      string
	session  string
}

// agyNormalize decodes and normalizes an Antigravity hook payload.
func agyNormalize(event string, data []byte) (Call, error) {
	decoded, err := decodeAgyEnvelope(data)
	if err != nil {
		return Call{Cwd: "", Session: decoded.session, Payloads: nil}, err
	}

	return Call{Cwd: decoded.cwd, Session: decoded.session, Payloads: agyPayloads(event, decoded)}, nil
}

// decodeAgyEnvelope parses an Antigravity hook JSON envelope. Only a non-object
// envelope, a non-string cwd, a non-object toolCall, or a non-object
// toolCall.args fails the whole payload; malformed scalar fields declare
// unreadable on their own canonical field.
func decodeAgyEnvelope(data []byte) (agyEnvelope, error) {
	var env agyEnvelope

	err := json.Unmarshal(data, &env.fields)
	if err != nil {
		return env, err
	}

	if env.fields == nil {
		return env, errNullPayload
	}

	env.session, _ = env.fields["conversationId"].(string)

	if raw, ok := env.fields["cwd"]; ok {
		if env.cwd, ok = raw.(string); !ok {
			return env, errCwdNotString
		}
	}

	if raw, hasCall := env.fields["toolCall"]; hasCall {
		var isObj bool
		if env.toolCall, isObj = raw.(map[string]any); !isObj {
			return env, errToolCallNotAnObject
		}

		if rawArgs, hasArgs := env.toolCall["args"]; hasArgs {
			if env.args, isObj = rawArgs.(map[string]any); !isObj {
				return env, errArgsNotAnObject
			}
		}
	}

	return env, nil
}

// agyPayloads converts a decoded Antigravity envelope into canonical payloads.
func agyPayloads(event string, decoded agyEnvelope) []rule.Payload {
	switch event {
	case eventUserPromptSubmit:
		return agyPromptPayloads(decoded.fields)
	case eventStop:
		return agyStopPayloads(decoded.fields)
	case eventSessionStart:
		return []rule.Payload{{Event: event, Kind: "", StopHookActive: false}}
	}

	return agyToolPayloads(event, decoded)
}

// agyPromptPayloads reads PreInvocation as UserPromptSubmit. Antigravity fires
// PreInvocation before every model call in a turn, so only the first invocation
// (invocationNum == 0, or absent) is evaluated as a prompt submission.
func agyPromptPayloads(fields map[string]any) []rule.Payload {
	if n, ok := fields["invocationNum"].(float64); ok && n > 0 {
		return nil
	}

	payload := rule.Payload{Event: eventUserPromptSubmit, Kind: "", StopHookActive: false}
	set(&payload, "prompt", fields, "lastUserInput")

	return []rule.Payload{payload}
}

// agyStopPayloads reads Stop, suppressing user-canceled and hook-terminated
// turns so a Stop block never overrides cancellation or a prompt block.
func agyStopPayloads(fields map[string]any) []rule.Payload {
	if reason, ok := fields["terminationReason"].(string); ok {
		if reason == agyReasonUserCanceled || reason == agyReasonTerminalCustom {
			return nil
		}
	}

	payload := rule.Payload{Event: eventStop, Kind: "", StopHookActive: false}

	if active, ok := fields["continuationActive"].(bool); ok {
		payload.StopHookActive = active
	} else if n, ok := fields["executionNum"].(float64); ok && n > 0 {
		payload.StopHookActive = true
	}

	return []rule.Payload{payload}
}

// agyToolPayloads converts a PreToolUse or PostToolUse envelope into canonical
// payloads, one per edit in an edit_file batch or per subagent in a batch.
func agyToolPayloads(event string, decoded agyEnvelope) []rule.Payload {
	payload := rule.Payload{Event: event, Kind: "", StopHookActive: false}
	name := agyToolName(&payload, decoded.toolCall)
	args := decoded.args

	switch name {
	case agyEditTool:
		return agyEdits(event, args)
	case agyInvokeSubagentTool:
		return agySubagents(event, args)
	}

	payload.Kind = agyKind(name)
	setTool(&payload, []string{name})

	if payload.Kind != kindFileEdit {
		set(&payload, commandKey, args, "CommandLine", commandKey)
	}

	set(&payload, agyPathField, args, "Path")
	set(&payload, agyContentField, args, "Content")
	set(&payload, agyModelField, args, "Model", agyModelField)
	set(&payload, "url", args, "Url", "URL", "url")

	switch name {
	case agyRunTool:
		agySetSandbox(&payload, args)
	case agyWriteTool:
		_, text := args["Content"].(string)
		writesEmpty(&payload, text)
	case agyCallMCPTool:
		set(&payload, agyServerField, args, "ServerName")
		agySetMCPToolAlias(&payload, args)
	case agyListResourcesTool, agyReadResourceTool:
		set(&payload, agyServerField, args, "ServerName")
	default:
		if payload.Kind == agyKindMCP {
			payload.SetField(agyUnreadableField, agyServerField)
		}
	}

	return []rule.Payload{payload}
}

// agyToolName reads toolCall.name, declaring tool unreadable if non-string.
func agyToolName(payload *rule.Payload, toolCall map[string]any) string {
	var name string

	if raw, ok := toolCall["name"]; ok {
		if name, ok = raw.(string); !ok {
			payload.SetField(agyUnreadableField, "tool")
		}
	}

	return name
}

// agyKind classifies documented Antigravity tools into canonical tool kinds.
func agyKind(name string) string {
	switch name {
	case "":
		return ""
	case agyRunTool:
		return kindShell
	case agyReadTool:
		return kindFileRead
	case agyWriteTool, agyEditTool:
		return kindFileEdit
	case agySearchWebTool:
		return agyKindNetwork
	case agyCallMCPTool, agyListResourcesTool, agyReadResourceTool:
		return agyKindMCP
	case agyInvokeSubagentTool:
		return agyKindAgent
	default:
		if strings.HasPrefix(name, "mcp_") {
			return agyKindMCP
		}

		return agyKindOther
	}
}

// agySetSandbox reads BypassSandbox on run_command into the canonical
// unsandboxed field.
func agySetSandbox(payload *rule.Payload, args map[string]any) {
	raw, present := args["BypassSandbox"]
	if !present {
		return
	}

	off, ok := raw.(bool)
	if !ok {
		payload.SetField(agyUnreadableField, "unsandboxed")

		return
	}

	if off {
		payload.SetField("unsandboxed", "true")
	}
}

// agySetMCPToolAlias adds ToolName as an additional tool Spelling on
// call_mcp_tool so rules naming the bare MCP tool name match it.
func agySetMCPToolAlias(payload *rule.Payload, args map[string]any) {
	raw, present := args["ToolName"]
	if !present {
		return
	}

	tool, ok := raw.(string)
	if !ok {
		payload.SetField(agyUnreadableField, "tool")

		return
	}

	if tool != "" {
		payload.SetField("tool", tool)
	}
}

// agyEdits produces one file_edit payload per replacement in an edit_file call,
// supporting both the Edits batch form and top-level Target/Replacement.
func agyEdits(event string, args map[string]any) []rule.Payload {
	if raw, present := args["Edits"]; present {
		entries, ok := raw.([]any)
		if !ok || len(entries) == 0 {
			return []rule.Payload{agyUnreadEdit(event, args)}
		}

		out := make([]rule.Payload, 0, len(entries))
		for _, item := range entries {
			entry, ok := item.(map[string]any)
			if !ok {
				out = append(out, agyUnreadEdit(event, args))

				continue
			}

			out = append(out, agyEditEntry(event, args, entry))
		}

		return out
	}

	return []rule.Payload{agyEditEntry(event, args, args)}
}

func agyEditEntry(event string, args, entry map[string]any) rule.Payload {
	payload := rule.Payload{Event: event, Kind: kindFileEdit, StopHookActive: false}
	setTool(&payload, []string{agyEditTool})
	set(&payload, agyPathField, args, "Path")
	set(&payload, agyContentField, entry, "Replacement")
	set(&payload, agyRemovedField, entry, "Target")
	_, text := entry["Replacement"].(string)
	writesEmpty(&payload, text)

	return payload
}

func agyUnreadEdit(event string, args map[string]any) rule.Payload {
	payload := rule.Payload{Event: event, Kind: kindFileEdit, StopHookActive: false}
	setTool(&payload, []string{agyEditTool})
	set(&payload, agyPathField, args, "Path")
	payload.SetField(agyUnreadableField, agyContentField)
	payload.SetField(agyUnreadableField, agyRemovedField)

	return payload
}

// agySubagents produces one agent payload per subagent spec in invoke_subagent,
// supporting both the Subagents batch array and single-subagent fields.
func agySubagents(event string, args map[string]any) []rule.Payload {
	if raw, present := args["Subagents"]; present {
		entries, ok := raw.([]any)
		if !ok || len(entries) == 0 {
			return []rule.Payload{agySubagent(event, nil)}
		}

		out := make([]rule.Payload, 0, len(entries))
		for _, item := range entries {
			entry, _ := item.(map[string]any)
			out = append(out, agySubagent(event, entry))
		}

		return out
	}

	return []rule.Payload{agySubagent(event, args)}
}

func agySubagent(event string, entry map[string]any) rule.Payload {
	payload := rule.Payload{Event: event, Kind: agyKindAgent, StopHookActive: false}
	setTool(&payload, []string{agyInvokeSubagentTool})

	if entry == nil {
		for _, field := range []string{agyAgentTypeField, agyAgentPromptField, agyModelField} {
			payload.SetField(agyUnreadableField, field)
		}

		return payload
	}

	set(&payload, agyAgentTypeField, entry, "TypeName")
	set(&payload, agyAgentPromptField, entry, "Prompt")
	set(&payload, agyModelField, entry, "Model", agyModelField)

	return payload
}

// agyHookOutput is the Antigravity hook JSON output shape (protojson camelCase).
type agyHookOutput struct {
	Decision            string          `json:"decision,omitempty"`
	Reason              string          `json:"reason,omitempty"`
	InjectSteps         []agyInjectStep `json:"injectSteps,omitempty"`
	TerminationBehavior string          `json:"terminationBehavior,omitempty"`
}

type agyInjectStep struct {
	SystemMessage *agySystemMessage `json:"systemMessage,omitempty"`
	ErrorMessage  *agyErrorMessage  `json:"errorMessage,omitempty"`
}

type agySystemMessage struct {
	SystemMessage string            `json:"systemMessage"`
	Metadata      map[string]string `json:"metadata,omitempty"`
}

type agyErrorMessage struct {
	UserMessage string `json:"userMessage"`
}

// agyDeliver writes the Antigravity hook JSON protocol on stdout and returns 0.
// Every event emits valid JSON (even on allow) so Antigravity does not log an
// invalid-JSON error on non-matching calls.
func agyDeliver(event, message, human string, delivery Delivery, stdout, stderr io.Writer) int {
	out := agyOutput(event, message, human, delivery.Outcome)
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)

	err := enc.Encode(out)
	if err != nil && delivery.Outcome == rule.Block {
		_, _ = io.WriteString(stderr, message+"\n")
	}

	return 0
}

func agyOutput(event, message, human string, delivered rule.Outcome) agyHookOutput {
	switch event {
	case eventPreToolUse:
		return agyPreToolOutput(message, human, delivered)
	case eventUserPromptSubmit:
		if delivered == rule.Block {
			return agyHookOutput{
				Decision:            "",
				Reason:              "",
				InjectSteps:         []agyInjectStep{{SystemMessage: nil, ErrorMessage: &agyErrorMessage{UserMessage: human}}},
				TerminationBehavior: agyTerminate,
			}
		}

		return agySystemInject(message, human)
	case eventSessionStart:
		return agySystemInject(message, human)
	case eventStop:
		if delivered == rule.Block {
			return agyHookOutput{Decision: agyDecisionContinue, Reason: message, InjectSteps: nil, TerminationBehavior: ""}
		}

		return agyHookOutput{Decision: agyDecisionAllow, Reason: "", InjectSteps: nil, TerminationBehavior: ""}
	default:
		return agyHookOutput{Decision: "", Reason: "", InjectSteps: nil, TerminationBehavior: ""}
	}
}

func agyPreToolOutput(message, human string, delivered rule.Outcome) agyHookOutput {
	switch delivered {
	case rule.Block:
		return agyHookOutput{Decision: agyDecisionDeny, Reason: message, InjectSteps: nil, TerminationBehavior: ""}
	case rule.Ask:
		return agyHookOutput{Decision: agyDecisionForceAsk, Reason: human, InjectSteps: nil, TerminationBehavior: ""}
	default:
		return agyHookOutput{Decision: agyDecisionAllow, Reason: human, InjectSteps: nil, TerminationBehavior: ""}
	}
}

func agySystemInject(message, human string) agyHookOutput {
	if message == "" && human == "" {
		return agyHookOutput{Decision: "", Reason: "", InjectSteps: nil, TerminationBehavior: ""}
	}

	var meta map[string]string
	if human != "" {
		meta = map[string]string{
			"source":        agyHookKey,
			"user_markdown": human,
		}
	}

	return agyHookOutput{
		Decision: "",
		Reason:   "",
		InjectSteps: []agyInjectStep{{
			SystemMessage: &agySystemMessage{SystemMessage: message, Metadata: meta},
			ErrorMessage:  nil,
		}},
		TerminationBehavior: "",
	}
}

// agyInstalled reports whether any Antigravity surface (CLI, App, IDE, or
// global customization config) has initialized its user directory.
func agyInstalled() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}

	for _, rel := range []string{
		".gemini/config",
		".gemini/antigravity-cli",
		".gemini/antigravity",
		".gemini/antigravity-ide",
	} {
		fi, err := os.Stat(filepath.Join(home, rel))
		if err == nil && fi.IsDir() {
			return true
		}
	}

	return false
}

// agyNativeEvent maps a canonical handrail event to its Antigravity hooks.json
// event key and reports whether Antigravity expects grouped matcher entries.
func agyNativeEvent(event string) (string, bool) {
	switch event {
	case eventPreToolUse, eventPostToolUse:
		return event, true
	case eventUserPromptSubmit:
		return agyEventPreInvocation, false
	default:
		return event, false
	}
}

// installAgy writes handrail's named hook block into ~/.gemini/config/hooks.json,
// preserving every other named hook in the file.
func (a Adapter) installAgy(bin string) (Installation, error) {
	var none Installation

	path := a.ConfigPath()

	cfg, err := a.read()
	if err != nil {
		return none, err
	}

	root := cfg.settings

	block, _ := root[agyHookKey].(map[string]any)
	if block == nil {
		block = map[string]any{}
	}

	delete(block, "enabled")

	for _, c := range a.events {
		event := c.name
		native, grouped := agyNativeEvent(event)

		handler := map[string]any{
			"type":     commandKey,
			commandKey: a.command(bin, event),
		}

		if grouped {
			groups := a.prune(block[native], event)
			block[native] = append(groups, map[string]any{
				"matcher": "*",
				hooksKey:  []any{handler},
			})
		} else {
			handlers := a.pruneFlat(block[native], event)
			block[native] = append(handlers, handler)
		}
	}

	root[agyHookKey] = block

	next, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return none, err
	}

	next = append(next, '\n')
	if string(next) == string(cfg.raw) {
		return Installation{Entries: len(a.events), Changed: false}, nil
	}

	return Installation{Entries: len(a.events), Changed: true}, write(path, next)
}

// pruneFlat drops previous handrail entries from a flat Antigravity event array
// while leaving any foreign handlers untouched.
func (a Adapter) pruneFlat(entries any, event string) []any {
	list, _ := entries.([]any)

	kept := make([]any, 0, len(list))
	for _, raw := range list {
		if hook, ok := raw.(map[string]any); ok {
			cmd, _ := hook[commandKey].(string)
			if _, ours := a.entryBinary(cmd, event); ours {
				continue
			}
		}

		kept = append(kept, raw)
	}

	return kept
}

// agyEntries inspects the handrail block in ~/.gemini/config/hooks.json for
// doctor.
func (a Adapter) agyEntries() ([]Entry, error) {
	cfg, err := a.read()
	if err != nil {
		return nil, err
	}

	block, _ := cfg.settings[agyHookKey].(map[string]any)

	out := make([]Entry, 0, len(a.events))
	for _, c := range a.events {
		event := c.name
		native, grouped := agyNativeEvent(event)
		entry := Entry{Event: event, Binary: "", Narrowed: false, Async: false}

		if grouped {
			a.findGroupedEntry(block[native], event, &entry)
		} else {
			a.findFlatEntry(block[native], event, &entry)
		}

		out = append(out, entry)
	}

	return out, nil
}

func (a Adapter) findGroupedEntry(rawGroups any, event string, entry *Entry) {
	groups, _ := rawGroups.([]any)
	for _, g := range groups {
		group, _ := g.(map[string]any)

		inner, _ := group[hooksKey].([]any)
		for _, h := range inner {
			hook, _ := h.(map[string]any)

			cmd, _ := hook[commandKey].(string)
			if bin, ok := a.entryBinary(cmd, event); ok {
				entry.Binary = bin
				entry.Narrowed = narrows(group["matcher"])
			}
		}
	}
}

func (a Adapter) findFlatEntry(rawHandlers any, event string, entry *Entry) {
	handlers, _ := rawHandlers.([]any)
	for _, h := range handlers {
		hook, _ := h.(map[string]any)

		cmd, _ := hook[commandKey].(string)
		if bin, ok := a.entryBinary(cmd, event); ok {
			entry.Binary = bin
		}
	}
}

// agyBypass reports settings that disable or shadow handrail's global
// Antigravity hooks: enabled: false on the global handrail block, or a
// workspace hooks.json defining a handrail block in a higher-priority
// customization directory (.agents, .agent, _agents, _agent).
func agyBypass(adapter Adapter, root, cwd string) (Bypass, error) {
	var out Bypass

	cfg, err := adapter.read()
	if err != nil {
		return out, err
	}

	if block, ok := cfg.settings[agyHookKey].(map[string]any); ok {
		if enabled, set := block["enabled"].(bool); set && !enabled {
			out.Disabled = append(out.Disabled,
				"hooks are disabled: "+agyHookKey+" has enabled: false in "+adapter.ConfigPath())
		}
	}

	for _, dir := range agyWorkspaceDirs(root, cwd) {
		for _, dot := range []string{".agents", ".agent", "_agents", "_agent"} {
			path := filepath.Join(dir, dot, "hooks.json")

			wcfg, err := readSettings(path)
			if err != nil {
				return out, err
			}

			if _, shadowed := wcfg.settings[agyHookKey]; shadowed {
				out.Disabled = append(out.Disabled,
					"workspace hooks at "+path+" define "+agyHookKey+" and can shadow the user-level handrail hook")
			}
		}
	}

	return out, nil
}

// agyWorkspaceDirs lists directories from cwd up to root, deduplicated, matching
// Antigravity's workspace customization traversal.
func agyWorkspaceDirs(root, cwd string) []string {
	cleanRoot := resolveDir(root)
	cur := resolveDir(cwd)

	if cur == "" {
		if cleanRoot == "" {
			return nil
		}

		return []string{cleanRoot}
	}

	if cleanRoot == "" || !withinDir(cleanRoot, cur) {
		return []string{cur}
	}

	var dirs []string

	for {
		dirs = append(dirs, cur)

		if cur == cleanRoot {
			break
		}

		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}

		cur = parent
	}

	return dirs
}

func resolveDir(dir string) string {
	if dir == "" {
		return ""
	}

	resolved, err := filepath.EvalSymlinks(dir)
	if err == nil {
		return filepath.Clean(resolved)
	}

	return filepath.Clean(dir)
}

func withinDir(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
