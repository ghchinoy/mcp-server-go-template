package main

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var serverStartTime = time.Now()

// NewMCPServer instantiates and configures a new MCP server instance with
// registered tools, prompts, and resources.
func NewMCPServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "mcp-server-go-template",
		Version: "1.0.0",
	}, &mcp.ServerOptions{
		Instructions: "You are connected to a production-grade Go MCP Server. " +
			"Use the provided tools to search dictionary definitions, query system diagnostics, or echo payloads.",
		KeepAlive: 30 * time.Second,
	})

	// ── 1. Register Tools ───────────────────────────────────────────────────

	// Tool 1: Echo
	mcp.AddTool(server, &mcp.Tool{
		Name:        "echo",
		Title:       "Echo Message",
		Description: "Echoes back the provided message payload with metadata.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, echoHandler)

	// Tool 2: Dictionary Lookup
	mcp.AddTool(server, &mcp.Tool{
		Name:        "dictionary_lookup",
		Title:       "Dictionary Lookup",
		Description: "Searches vocabulary terms across definitions, parts of speech, and categories.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, dictionaryLookupHandler)

	// Tool 3: System Info
	mcp.AddTool(server, &mcp.Tool{
		Name:        "system_info",
		Title:       "System Diagnostics",
		Description: "Returns runtime server diagnostics, platform details, and uptime.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, systemInfoHandler)

	// Tool 4: Admin Purge Cache (Granular Scope Gated via RequireScope)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "admin_purge_cache",
		Title:       "Purge System Cache",
		Description: "Flushes runtime cache partitions (requires 'admin:access' scope).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, RequireScope("admin:access", adminPurgeCacheHandler))

	// ── 2. Register Prompts ─────────────────────────────────────────────────

	server.AddPrompt(&mcp.Prompt{
		Name:        "guided-lookup",
		Title:       "Guided Dictionary Lookup",
		Description: "Guides the assistant to look up a word and provide etymological context.",
		Arguments: []*mcp.PromptArgument{
			{Name: "word", Title: "Word to Lookup", Description: "The term or keyword to analyze", Required: true},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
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

	// ── 3. Register Resources ───────────────────────────────────────────────

	server.AddResource(&mcp.Resource{
		URI:         "template://stats",
		Name:        "ServerStats",
		Title:       "Server Statistics",
		Description: "Live server uptime and runtime memory statistics.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)

		stats := map[string]any{
			"uptime_seconds": time.Since(serverStartTime).Seconds(),
			"go_version":     runtime.Version(),
			"goroutines":     runtime.NumGoroutine(),
			"alloc_bytes":    mem.Alloc,
			"total_alloc":    mem.TotalAlloc,
			"timestamp":      time.Now().UTC().Format(time.RFC3339),
		}

		data, err := json.MarshalIndent(stats, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to marshal resource stats: %w", err)
		}

		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{
					URI:      "template://stats",
					MIMEType: "application/json",
					Text:     string(data),
				},
			},
		}, nil
	})

	return server
}

// ── Tool Arguments & Handlers ───────────────────────────────────────────────

type EchoArgs struct {
	Message string `json:"message" jsonschema:"The text message to echo back"`
}

type EchoResult struct {
	Message   string `json:"message"`
	Length    int    `json:"length"`
	Timestamp string `json:"timestamp"`
}

func echoHandler(ctx context.Context, req *mcp.CallToolRequest, args EchoArgs) (*mcp.CallToolResult, *EchoResult, error) {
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

type DictionaryLookupArgs struct {
	Query    string `json:"query" jsonschema:"The term or keyword to search for (e.g. 'star', 'wisdom')"`
	Language string `json:"language,omitempty" jsonschema:"Optional language filter code (e.g. 'en', 'es', 'fr')"`
}

type DictionaryEntry struct {
	Word         string   `json:"word"`
	Definition   string   `json:"definition"`
	PartOfSpeech string   `json:"part_of_speech"`
	Tags         []string `json:"tags"`
}

type DictionaryLookupResult struct {
	Query   string            `json:"query"`
	Matches []DictionaryEntry `json:"matches"`
	Total   int               `json:"total"`
}

// Sample in-memory lexicon database
var sampleLexicon = []DictionaryEntry{
	{Word: "star", Definition: "A luminous celestial body consisting of plasma.", PartOfSpeech: "noun", Tags: []string{"astronomy", "celestial"}},
	{Word: "light", Definition: "Electromagnetic radiation that can be perceived by the human eye.", PartOfSpeech: "noun", Tags: []string{"physics", "optics"}},
	{Word: "wisdom", Definition: "The ability to contemplate and act using knowledge, experience, and common sense.", PartOfSpeech: "noun", Tags: []string{"philosophy", "cognition"}},
	{Word: "haven", Definition: "A place of safety or refuge; a harbor.", PartOfSpeech: "noun", Tags: []string{"nautical", "geography"}},
	{Word: "elven", Definition: "Relating to or characteristic of elves.", PartOfSpeech: "adjective", Tags: []string{"fantasy", "mythology"}},
}

func dictionaryLookupHandler(ctx context.Context, req *mcp.CallToolRequest, args DictionaryLookupArgs) (*mcp.CallToolResult, *DictionaryLookupResult, error) {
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

type SystemInfoResult struct {
	OS            string  `json:"os"`
	Architecture  string  `json:"architecture"`
	GoVersion     string  `json:"go_version"`
	NumCPU        int     `json:"num_cpu"`
	UptimeSeconds float64 `json:"uptime_seconds"`
}

func systemInfoHandler(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *SystemInfoResult, error) {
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

type AdminPurgeCacheArgs struct {
	Partition string `json:"partition,omitempty" jsonschema:"Optional cache partition to purge (e.g. 'lexicon', 'sessions', or 'all')"`
}

type AdminPurgeCacheResult struct {
	Partition string `json:"partition"`
	Status    string `json:"status"`
	PurgedAt  string `json:"purged_at"`
}

func adminPurgeCacheHandler(ctx context.Context, req *mcp.CallToolRequest, args AdminPurgeCacheArgs) (*mcp.CallToolResult, *AdminPurgeCacheResult, error) {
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
