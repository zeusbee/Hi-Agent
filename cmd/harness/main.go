package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/zeusbee/Hi-Agent/chat"
	"github.com/zeusbee/Hi-Agent/engine"
	"github.com/zeusbee/Hi-Agent/mcp"
	"github.com/zeusbee/Hi-Agent/protocol"
	"github.com/zeusbee/Hi-Agent/session"
	"github.com/zeusbee/Hi-Agent/tools"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type config struct {
	Listen             string          `json:"listen"`
	BaseURL            string          `json:"base_url"`
	Model              string          `json:"model"`
	Workspace          string          `json:"workspace"`
	Sessions           string          `json:"sessions"`
	MaxRounds          int             `json:"max_rounds"`
	Parallel           int             `json:"parallel"`
	ContextBytes       int             `json:"context_bytes"`
	MaxDepth           int             `json:"max_depth"`
	SubagentParallel   int             `json:"subagent_parallel"`
	ToolTimeoutSeconds int             `json:"tool_timeout_seconds"`
	MCP                []mcp.MCPConfig `json:"mcp"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	path := flag.String("config", "config.example.json", "JSON config path")
	flag.Parse()
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer f.Close()
	c := config{Listen: "127.0.0.1:8080", Workspace: "workspace", Sessions: ".sessions", MaxRounds: 8, Parallel: 4, ContextBytes: 64000, MaxDepth: 2, SubagentParallel: 2, ToolTimeoutSeconds: 30}
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return err
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return errors.New("invalid base_url")
	}
	if c.Model == "" {
		return errors.New("model required")
	}
	token := os.Getenv("HARNESS_API_TOKEN")
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) && len(token) < 24 {
		return errors.New("non-loopback listen requires HARNESS_API_TOKEN of at least 24 characters")
	}
	if err = os.MkdirAll(c.Workspace, 0700); err != nil {
		return err
	}
	s, err := session.NewStore(c.Sessions)
	if err != nil {
		return err
	}
	r := tools.NewRegistry()
	root, err := tools.Files(r, c.Workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var clients []*mcp.MCP
	defer func() {
		for _, m := range clients {
			_ = m.Close()
		}
	}()
	for _, mc := range c.MCP {
		m, err := mcp.StartMCP(ctx, mc, r)
		if err != nil {
			return fmt.Errorf("MCP %s: %w", mc.Name, err)
		}
		clients = append(clients, m)
	}
	opts := engine.Options{MaxRounds: c.MaxRounds, Parallel: c.Parallel, ContextBytes: c.ContextBytes, MaxDepth: c.MaxDepth, SubagentParallel: c.SubagentParallel, ToolTimeout: time.Duration(c.ToolTimeoutSeconds) * time.Second}
	model := &chat.OpenAI{BaseURL: c.BaseURL, APIKey: os.Getenv("OPENAI_API_KEY"), Model: c.Model}
	e, err := engine.NewEngine(model, r, s, opts)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: c.Listen, Handler: protocol.Handler(e, token), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan error, 1)
	go func() { log.Printf("listening on %s", c.Listen); done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}
