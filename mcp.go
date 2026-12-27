package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"runtime"
	"runtime/metrics"
	"strings"
	"time"

	"github.com/ghchinoy/mcpkit/authutil"
	"github.com/ghchinoy/mcpkit/skills"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed runtime_skills
var runtimeSkillsFS embed.FS

const (
	serverVersion          = "2.2.0"
	serverWebsiteURL       = "https://github.com/ghchinoy/mcp-server-go-template"
	lexiconResourcePrefix  = "lexicon://word/"
	lexiconURITemplate     = "lexicon://word/{word}"
	statsResourceURI       = "template://stats"
	listCacheTTLMs         = 60_000
	lexiconEntryCacheTTLMs = 300_000
	serverIconDataURI      = "data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHZpZXdCb3g9IjAgMCAyNCAyNCIgZmlsbD0ibm9uZSIgc3Ryb2tlPSIjMDBBREQ4IiBzdHJva2Utd2lkdGg9IjIiPjxjaXJjbGUgY3g9IjEyIiBjeT0iMTIiIHI9IjkiLz48cGF0aCBkPSJNOCAxMmg4TTEyIDh2OCIvPjwvc3ZnPg=="
)

var (
	serverStartTime = time.Now()
	sharedSchemas   = mcp.NewSchemaCache()
)

func boolPtr(v bool) *bool { return &v }

// NewMCPServer instantiates and configures a modern MCP 2026-07-28 compliant server
// instance with dual-emit tools, resource templates, completions, icons, canonical
// receiving telemetry middleware, and SEP-2549 client-side cache hints.
func NewMCPServer(logger *slog.Logger) *mcp.Server {
	return NewMCPServerWithHooks(logger, nil)
}

// NewMCPServerWithHooks instantiates an MCP server and optionally registers an
// external MCP receiving middleware (such as OpenTelemetry tracing/metrics) via hooks.
func NewMCPServerWithHooks(logger *slog.Logger, hooks *telemetry.ServerHooks) *mcp.Server {
	if logger == nil {
		logger = slog.Default()
	}

	serverIcon := []mcp.Icon{
		{
			Source:   serverIconDataURI,
			MIMEType: "image/svg+xml",
			Sizes:    []string{"any"},
		},
	}

	skillOpts := &skills.Options{
		Root:          "runtime_skills",
		DirectoryRead: true,
		CacheTTLMs:    lexiconEntryCacheTTLMs,
		CacheScope:    "public",
	}
	caps := &mcp.ServerCapabilities{}
	skills.ApplyCapabilities(caps, skillOpts)

	server := mcp.NewServer(&mcp.Implementation{
		Name:        serverName,
		Title:       "Go MCP Server Template",
		Description: "Stateless, dual-transport, zero-trust Model Context Protocol server starter template in Go.",
		Version:     serverVersion,
		WebsiteURL:  serverWebsiteURL,
		Icons:       serverIcon,
	}, &mcp.ServerOptions{
		Instructions: "You are connected to a production-grade Go MCP Server supporting MCP 2026-07-28. " +
			"Use the provided tools to search dictionary definitions, query system diagnostics, or echo payloads, " +
			"read lexicon://word/{word} resources for direct vocabulary lookups, and discover workflow skills via skills/list.",
		Logger:      telemetry.StatelessServerLogger(logger),
		SchemaCache: sharedSchemas,
		// KeepAlive and KeepAliveFailureThreshold are intentionally omitted:
		// ServerOptions.KeepAlive issues server->client JSON-RPC "ping" RPCs,
		// which stateless Streamable HTTP transports reject ("stateless servers
		// cannot make requests"), killing long-lived subscriptions/listen streams.
		// Transport-level StreamableHTTPOptions.StreamKeepAlive handles SSE
		// heartbeats without server-initiated requests.
		//
		// Explicitly omit the deprecated MCP logging capability (SEP-2577);
		// tools, prompts, resources, and completions are inferred from registrations.
		Capabilities:      caps,
		CompletionHandler: completionHandler,
		SetCacheable:      setCacheablePolicy,
	})

	if _, err := skills.Register(server, runtimeSkillsFS, skillOpts); err != nil {
		logger.Error("failed to register embedded SEP-2640 runtime skills", "error", err)
	}

	server.AddReceivingMiddleware(telemetry.MCPTelemetryMiddleware(logger))
	if hooks != nil && hooks.MCPMiddleware != nil {
		server.AddReceivingMiddleware(hooks.MCPMiddleware)
	}

	// ── 1. Register Tools ───────────────────────────────────────────────────

	// Tool 1: Echo
	mcp.AddTool(server, &mcp.Tool{
		Name:        "echo",
		Title:       "Echo Message",
		Description: "Echoes back the provided message payload with metadata.",
		Icons:       serverIcon,
		Annotations: &mcp.ToolAnnotations{
			Title:           "Echo Message",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, echoHandler)

	// Tool 2: Dictionary Lookup
	mcp.AddTool(server, &mcp.Tool{
		Name:        "dictionary_lookup",
		Title:       "Dictionary Lookup",
		Description: "Searches vocabulary terms across definitions, parts of speech, and categories.",
		Icons:       serverIcon,
		Annotations: &mcp.ToolAnnotations{
			Title:           "Dictionary Lookup",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, dictionaryLookupHandler)

	// Tool 3: System Info
	mcp.AddTool(server, &mcp.Tool{
		Name:        "system_info",
		Title:       "System Diagnostics",
		Description: "Returns runtime server diagnostics, platform details, and uptime.",
		Icons:       serverIcon,
		Annotations: &mcp.ToolAnnotations{
			Title:           "System Diagnostics",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(false),
		},
	}, systemInfoHandler)

	// Tool 4: Admin Purge Cache (Granular Scope Gated via RequireScope)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin_purge_cache",
		Title:       "Purge System Cache",
		Description: "Flushes runtime cache partitions (requires 'admin:access' scope).",
		Icons:       serverIcon,
		Annotations: &mcp.ToolAnnotations{
			Title:           "Purge System Cache",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, authutil.RequireScope("admin:access", adminPurgeCacheHandler))

	// ── 2. Register Prompts ─────────────────────────────────────────────────

	server.AddPrompt(&mcp.Prompt{
		Name:        "guided-lookup",
		Title:       "Guided Dictionary Lookup",
		Description: "Guides the assistant to look up a word and provide etymological context.",
		Icons:       serverIcon,
		Arguments: []*mcp.PromptArgument{
			{Name: "word", Title: "Word to Lookup", Description: "The term or keyword to analyze", Required: true},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		word := req.Params.Arguments["word"]
		promptText := fmt.Sprintf(
			"Please use the `dictionary_lookup` tool to find the definition of %q. "+
				"Present the result clearly with grammatical class and sample usage.", word,
		)
		return &mcp.GetPromptResult{
			Description: "Guided dictionary analysis workflow",
			Messages: []*mcp.PromptMessage{
				{
					Role:    "user",
					Content: &mcp.TextContent{Text: promptText},
				},
			},
		}, nil
	})

	// ── 3. Register Resources & Resource Templates ──────────────────────────

	server.AddResource(&mcp.Resource{
		URI:         statsResourceURI,
		Name:        "ServerStats",
		Title:       "Server Statistics",
		Description: "Live server uptime and runtime memory statistics.",
		MIMEType:    "application/json",
		Icons:       serverIcon,
	}, func(_ context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		samples := []metrics.Sample{
			{Name: "/memory/classes/heap/objects:bytes"},
			{Name: "/gc/heap/allocs:bytes"},
		}
		metrics.Read(samples)

		var allocBytes, totalAlloc uint64
		if samples[0].Value.Kind() == metrics.KindUint64 {
			allocBytes = samples[0].Value.Uint64()
		}
		if samples[1].Value.Kind() == metrics.KindUint64 {
			totalAlloc = samples[1].Value.Uint64()
		}

		stats := map[string]any{
			"uptime_seconds": time.Since(serverStartTime).Seconds(),
			"go_version":     runtime.Version(),
			"goroutines":     runtime.NumGoroutine(),
			"alloc_bytes":    allocBytes,
			"total_alloc":    totalAlloc,
			"timestamp":      time.Now().UTC().Format(time.RFC3339),
		}

		data, err := json.MarshalIndent(stats, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshaling resource stats: %w", err)
		}

		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{
					URI:      statsResourceURI,
					MIMEType: "application/json",
					Text:     string(data),
				},
			},
		}, nil
	})

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: lexiconURITemplate,
		Name:        "LexiconEntry",
		Title:       "Lexicon Word Entry",
		Description: "Returns a single dictionary entry by word slug (e.g. lexicon://word/star).",
		MIMEType:    "application/json",
		Icons:       serverIcon,
	}, lexiconResourceHandler)

	return server
}

// setCacheablePolicy applies SEP-2549 client caching hints across discover, list,
// and resource read responses.
func setCacheablePolicy(_ context.Context, req mcp.Request, cacheable *mcp.Cacheable) {
	if req != nil && mcp.HasParams(req) {
		if params, ok := req.GetParams().(*mcp.ReadResourceParams); ok {
			if params.URI == statsResourceURI {
				cacheable.TTLMs = 0
				cacheable.CacheScope = "private"
				return
			}
			if strings.HasPrefix(params.URI, lexiconResourcePrefix) || skills.IsSkillResourceURI(params.URI) {
				cacheable.TTLMs = lexiconEntryCacheTTLMs
				cacheable.CacheScope = "public"
				return
			}
		}
	}
	// Preserve explicit TTLs already set by extension handlers (e.g. mcpkit/skills).
	if cacheable.TTLMs > 0 {
		return
	}
	// server/discover, tools/list, prompts/list, resources/list, resources/templates/list
	cacheable.TTLMs = listCacheTTLMs
	cacheable.CacheScope = "public"
}

// completionHandler serves argument autocompletion for guided-lookup prompt and
// lexicon://word/{word} resource template arguments.
func completionHandler(_ context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	if req.Params == nil || req.Params.Ref == nil {
		return &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: []string{}}}, nil
	}

	isWordArg := req.Params.Argument.Name == "word" &&
		((req.Params.Ref.Type == "ref/prompt" && req.Params.Ref.Name == "guided-lookup") ||
			(req.Params.Ref.Type == "ref/resource" && req.Params.Ref.URI == lexiconURITemplate))

	if !isWordArg {
		return &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: []string{}}}, nil
	}

	prefix := strings.ToLower(strings.TrimSpace(req.Params.Argument.Value))
	var values []string
	for _, entry := range sampleLexicon {
		if prefix == "" || strings.HasPrefix(strings.ToLower(entry.Word), prefix) {
			values = append(values, entry.Word)
		}
	}
	if values == nil {
		values = []string{}
	}

	return &mcp.CompleteResult{
		Completion: mcp.CompletionResultDetails{
			Values: values,
			Total:  len(values),
		},
	}, nil
}

func lexiconResourceHandler(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	rawWord := strings.TrimPrefix(req.Params.URI, lexiconResourcePrefix)
	word, err := url.PathUnescape(rawWord)
	if err != nil {
		return nil, fmt.Errorf("invalid lexicon resource URI %q: %w", req.Params.URI, err)
	}
	word = strings.ToLower(strings.TrimSpace(word))

	for _, entry := range sampleLexicon {
		if strings.EqualFold(entry.Word, word) {
			data, err := json.MarshalIndent(entry, "", "  ")
			if err != nil {
				return nil, fmt.Errorf("marshaling lexicon entry %q: %w", word, err)
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{
					{
						URI:      req.Params.URI,
						MIMEType: "application/json",
						Text:     string(data),
					},
				},
			}, nil
		}
	}

	return nil, mcp.ResourceNotFoundError(req.Params.URI)
}

// ── Tool Arguments & Handlers ───────────────────────────────────────────────

// EchoArgs defines input parameters for the echo tool.
type EchoArgs struct {
	Message string `json:"message" jsonschema:"The text message to echo back"`
}

// EchoResult defines the structured output returned by the echo tool.
type EchoResult struct {
	Message   string `json:"message"`
	Length    int    `json:"length"`
	Timestamp string `json:"timestamp"`
}

func echoHandler(_ context.Context, _ *mcp.CallToolRequest, args EchoArgs) (*mcp.CallToolResult, *EchoResult, error) {
	msg := strings.TrimSpace(args.Message)
	if msg == "" {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "Error: message parameter cannot be empty."},
			},
			IsError: true,
		}, nil, nil
	}

	result := &EchoResult{
		Message:   msg,
		Length:    len(msg),
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}

	// Dual-emit: return Markdown content for standard LLMs and structured result for typed agents.
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: fmt.Sprintf("Echo: %s (length: %d chars)", result.Message, result.Length)},
		},
	}, result, nil
}

// DictionaryLookupArgs defines input parameters for the dictionary_lookup tool.
type DictionaryLookupArgs struct {
	Query    string `json:"query" jsonschema:"The term or keyword to search for (e.g. 'star', 'wisdom')"`
	Language string `json:"language,omitempty" jsonschema:"Optional language filter code (e.g. 'en', 'es', 'fr')"`
}

// DictionaryEntry represents a single term in the in-memory lexicon.
type DictionaryEntry struct {
	Word         string   `json:"word"`
	Definition   string   `json:"definition"`
	PartOfSpeech string   `json:"part_of_speech"`
	Tags         []string `json:"tags"`
}

// DictionaryLookupResult defines the structured output returned by dictionary_lookup.
type DictionaryLookupResult struct {
	Query   string            `json:"query"`
	Matches []DictionaryEntry `json:"matches"`
	Total   int               `json:"total"`
}

var sampleLexicon = []DictionaryEntry{
	{Word: "star", Definition: "A luminous celestial body consisting of plasma.", PartOfSpeech: "noun", Tags: []string{"astronomy", "celestial"}},
	{Word: "light", Definition: "Electromagnetic radiation that can be perceived by the human eye.", PartOfSpeech: "noun", Tags: []string{"physics", "optics"}},
	{Word: "wisdom", Definition: "The ability to contemplate and act using knowledge, experience, and common sense.", PartOfSpeech: "noun", Tags: []string{"philosophy", "cognition"}},
	{Word: "haven", Definition: "A place of safety or refuge; a harbor.", PartOfSpeech: "noun", Tags: []string{"nautical", "geography"}},
	{Word: "elven", Definition: "Relating to or characteristic of elves.", PartOfSpeech: "adjective", Tags: []string{"fantasy", "mythology"}},
}

func dictionaryLookupHandler(_ context.Context, _ *mcp.CallToolRequest, args DictionaryLookupArgs) (*mcp.CallToolResult, *DictionaryLookupResult, error) {
	q := strings.ToLower(strings.TrimSpace(args.Query))
	if q == "" {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "Error: query parameter is required."},
			},
			IsError: true,
		}, nil, nil
	}

	var matches []DictionaryEntry
	for _, entry := range sampleLexicon {
		if strings.Contains(strings.ToLower(entry.Word), q) || strings.Contains(strings.ToLower(entry.Definition), q) {
			matches = append(matches, entry)
		}
	}

	result := &DictionaryLookupResult{
		Query:   args.Query,
		Matches: matches,
		Total:   len(matches),
	}

	if len(matches) == 0 {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("No dictionary matches found for %q.", args.Query)},
			},
		}, result, nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d match(es) for **%s**:\n\n", len(matches), args.Query))
	for _, m := range matches {
		sb.WriteString(fmt.Sprintf("* **%s** (*%s*): %s\n", m.Word, m.PartOfSpeech, m.Definition))
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: sb.String()},
		},
	}, result, nil
}

// SystemInfoResult defines runtime diagnostic metadata returned by system_info.
type SystemInfoResult struct {
	OS            string  `json:"os"`
	Architecture  string  `json:"architecture"`
	GoVersion     string  `json:"go_version"`
	NumCPU        int     `json:"num_cpu"`
	UptimeSeconds float64 `json:"uptime_seconds"`
}

func systemInfoHandler(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *SystemInfoResult, error) {
	info := &SystemInfoResult{
		OS:            runtime.GOOS,
		Architecture:  runtime.GOARCH,
		GoVersion:     runtime.Version(),
		NumCPU:        runtime.NumCPU(),
		UptimeSeconds: time.Since(serverStartTime).Seconds(),
	}

	text := fmt.Sprintf(
		"### System Diagnostics\n"+
			"* **OS / Arch:** %s / %s\n"+
			"* **Go Version:** %s\n"+
			"* **CPUs:** %d\n"+
			"* **Uptime:** %.1f seconds\n",
		info.OS, info.Architecture, info.GoVersion, info.NumCPU, info.UptimeSeconds,
	)

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}, info, nil
}

// AdminPurgeCacheArgs defines input parameters for the admin_purge_cache tool.
type AdminPurgeCacheArgs struct {
	Partition string `json:"partition,omitempty" jsonschema:"Optional cache partition to purge (e.g. 'lexicon', 'sessions', or 'all')"`
}

// AdminPurgeCacheResult defines the structured output returned by admin_purge_cache.
type AdminPurgeCacheResult struct {
	Partition string `json:"partition"`
	Status    string `json:"status"`
	PurgedAt  string `json:"purged_at"`
}

func adminPurgeCacheHandler(_ context.Context, _ *mcp.CallToolRequest, args AdminPurgeCacheArgs) (*mcp.CallToolResult, *AdminPurgeCacheResult, error) {
	partition := strings.TrimSpace(args.Partition)
	if partition == "" {
		partition = "all"
	}

	result := &AdminPurgeCacheResult{
		Partition: partition,
		Status:    "success",
		PurgedAt:  time.Now().UTC().Format(time.RFC3339),
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: fmt.Sprintf("Admin Cache Purge: successfully flushed partition %q at %s.", result.Partition, result.PurgedAt),
			},
		},
	}, result, nil
}
