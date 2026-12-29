package backend

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var agentCommands = map[string]string{
	"context": "[--max-tokens N]", "prompt": "[--max-tokens N]", "hook": "< SessionStart.json",
	"changes": "CURSOR", "source": "ITEM_ID", "search": "TEXT [--source PLATFORM] [--limit 1..12]",
	"session list": "[--source PLATFORM] [--limit 1..50] [--offset N]",
	"session get":  "ID", "session messages": "ID [--last 1..50] [--offset N]",
	"memory list": "[--limit 1..50]", "memory search": "TEXT [--limit 1..50]",
	"memory propose": "--stdin", "status": "", "doctor": "", "help": "", "version": "",
}

var errAgentUsage = errors.New("Invalid arguments. Run memodock help for usage")

type agentRequest struct {
	command, value, project, platform string
	limit, offset, budget             int
}

func parseAgent(args []string) (agentRequest, error) {
	req := agentRequest{command: "help", project: ".", limit: 10}
	if len(args) > 0 && args[0] != "--help" && args[0] != "--json" {
		req.command, args = args[0], args[1:]
		if req.command == "session" || req.command == "memory" {
			if len(args) == 0 {
				return req, errAgentUsage
			}
			req.command += " " + args[0]
			args = args[1:]
		}
	} else if len(args) > 0 && args[0] == "--help" {
		args = args[1:]
	}
	if _, ok := agentCommands[req.command]; !ok {
		return req, errAgentUsage
	}
	switch req.command {
	case "changes", "source", "search", "session get", "session messages", "memory search":
		// 检索词也可能是命令行选项本身，允许用双连字符分隔。
		if sep := slices.Index(args, "--"); sep >= 0 && (req.command == "search" || req.command == "memory search") {
			if sep+2 != len(args) {
				return req, errAgentUsage
			}
			req.value, args = args[sep+1], args[:sep]
		} else if len(args) > 0 && !strings.HasPrefix(args[0], "--") {
			req.value, args = args[0], args[1:]
		}
		if strings.TrimSpace(req.value) == "" {
			return req, errAgentUsage
		}
	}
	flags := flag.NewFlagSet("memodock", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if req.command != "prompt" && req.command != "hook" {
		flags.Bool("json", false, "")
	}
	flags.StringVar(&req.project, "project", ".", "")
	var stdin bool
	switch req.command {
	case "context", "prompt":
		flags.IntVar(&req.budget, "max-tokens", math.MaxInt, "")
	case "memory propose":
		flags.BoolVar(&stdin, "stdin", false, "")
	case "search":
		flags.StringVar(&req.platform, "source", "", "")
		flags.IntVar(&req.limit, "limit", 5, "")
	case "session list":
		flags.StringVar(&req.platform, "source", "", "")
		flags.IntVar(&req.offset, "offset", 0, "")
		flags.IntVar(&req.limit, "limit", 10, "")
	case "session messages":
		flags.IntVar(&req.offset, "offset", 0, "")
		flags.IntVar(&req.limit, "last", 10, "")
	case "memory list", "memory search":
		flags.IntVar(&req.limit, "limit", 12, "")
	}
	if flags.Parse(args) != nil || flags.NArg() != 0 || req.offset < 0 || req.limit < 1 || req.limit > 50 {
		return req, errAgentUsage
	}
	if (req.command == "search" && req.limit > 12) || (req.command == "memory propose" && !stdin) ||
		((req.command == "context" || req.command == "prompt") && req.budget < 1) {
		return req, errAgentUsage
	}
	return req, nil
}

// 启用状态与入口归属一起保存，卸载另一份应用不能撤销当前安装的授权。
type CLIInstallation struct {
	Executable string `json:"executable"`
	Managed    bool   `json:"managed,omitempty"`
}

func ReadCLIInstallation(dir string) (CLIInstallation, error) {
	var state CLIInstallation
	raw, err := os.ReadFile(filepath.Join(dir, "agent-cli-enabled"))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if json.Unmarshal(raw, &state) != nil || !filepath.IsAbs(state.Executable) {
		return CLIInstallation{}, errors.New("Invalid CLI installation")
	}
	return state, nil
}

func (state CLIInstallation) Save(dir string) error {
	path := filepath.Join(dir, "agent-cli-enabled")
	if state.Executable != "" {
		return writeAtomic(path, []byte(jsonText(state)))
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func checkAgentAccess(dir string) error {
	state, err := ReadCLIInstallation(dir)
	if err != nil {
		return err
	}
	if state.Executable == "" {
		return errors.New("Enable CLI in MemoDock Settings first")
	}
	config, err := (&Store{Dir: dir}).readConfig()
	if err != nil {
		return err
	}
	if truth(config["requirePairingToken"]) {
		token := os.Getenv("MEMODOCK_TOKEN")
		raw, err := os.ReadFile(filepath.Join(dir, "auth-token"))
		if err != nil || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(strings.TrimSpace(string(raw)))) != 1 {
			return errors.New("Strict pairing requires MEMODOCK_TOKEN")
		}
	}
	return nil
}

func AgentCLI(args []string, in io.Reader, out, stderr io.Writer) int {
	req, err := parseAgent(args)
	if err == nil {
		err = req.run(in, out)
	}
	if err == nil {
		return 0
	}
	code, kind := 1, "request_failed"
	if errors.Is(err, errAgentUsage) || errors.Is(err, errContextProject) {
		code, kind = 2, "invalid_arguments"
	}
	json.NewEncoder(stderr).Encode(M{"ok": false, "error": M{"code": kind, "message": err.Error()}})
	return code
}

func (req agentRequest) run(in io.Reader, out io.Writer) (result error) {
	write := func(data any) error { return json.NewEncoder(out).Encode(M{"ok": true, "data": data}) }
	switch req.command {
	case "help":
		return write(M{"commands": agentCommands, "usage": "memodock COMMAND [VALUE] [--project .|ABSOLUTE_PATH] [--json]", "scope": "local project only", "write": "memory propose (pending review)"})
	case "version":
		return write(M{"version": version})
	}
	location, err := OpenLocation()
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, location.Close()) }()
	dir := location.Directory
	if err := checkAgentAccess(dir); err != nil {
		return err
	}
	project, err := cliProject(dir, req.project)
	if err != nil {
		return err
	}
	var input M
	if req.command == "hook" || req.command == "memory propose" {
		input, err = projectCLIInput(in, project, req.command == "hook")
		if err != nil {
			return err
		}
		// 等待标准输入时可能已经撤销授权或切换到严格配对。
		if err = checkAgentAccess(dir); err != nil {
			return err
		}
	}
	var store *Store
	if req.command == "memory propose" {
		if _, err := os.Stat(filepath.Join(dir, "memodock.db")); err != nil {
			return errors.New("Open MemoDock once and check MEMODOCK_DATA_DIR")
		}
		store, err = OpenStore(dir)
	} else {
		store, err = OpenSnapshot(dir)
	}
	if err != nil {
		return fmt.Errorf("Open MemoDock once and check MEMODOCK_DATA_DIR: %w", err)
	}
	defer func() { result = errors.Join(result, store.Close()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	memory := NewMemory(store)
	var data any
	switch req.command {
	case "doctor":
		if _, err := store.Query("SELECT c.workspace_cwd,m.seq FROM conversations c JOIN messages m ON m.conversation_id=c.id LIMIT 0"); err != nil {
			return err
		}
		folders, err := loadProjectFolders(store)
		if err != nil {
			return err
		}
		return write(M{"version": version, "readable": true, "folders": len(folders.members(project)), "project": project})
	case "context", "prompt", "status", "hook":
		snapshot, err := memory.ProjectContext(ctx, project, "")
		if err != nil {
			return err
		}
		if req.command == "hook" {
			return json.NewEncoder(out).Encode(snapshot.sessionStart())
		}
		if req.command == "status" {
			return write(M{"version": version, "projectId": snapshot.ProjectID, "conversations": snapshot.Conversations, "messages": snapshot.Messages, "proposals": snapshot.Proposals, "readable": true})
		}
		return req.writeContext(snapshot, out)
	case "memory propose":
		data, err = store.agentProposal(ctx, project, input)
	case "changes":
		data, err = memory.projectTool(ctx, project, "get_project_changes", M{"cursor": req.value})
	case "source":
		data, err = memory.projectTool(ctx, project, "get_project_source", M{"id": req.value})
	case "search":
		params, validation := validatedArgs(projectTools(), "search_project_evidence", M{"query": req.value, "limit": float64(req.limit)}, true)
		if validation != nil {
			return validation
		}
		data, err = memory.filteredEvidence(ctx, project, str(params["query"]), req.platform, req.limit)
	case "session list", "session get", "session messages":
		data, err = memory.agentSessions(ctx, project, req.value, req.platform, req.limit, req.offset)
	case "memory list", "memory search":
		input := M{"limit": float64(req.limit)}
		if req.value != "" {
			input["query"] = req.value
		}
		data, err = memory.projectTool(ctx, project, "read_project_memory", input)
	default:
		return errAgentUsage
	}
	if err != nil {
		return err
	}
	return write(data)
}

func (s *Store) agentProposal(ctx context.Context, project string, input M) (any, error) {
	var data any
	err := s.Transaction(func(tx *Store) error {
		// 等待资料库写锁时可能已撤销授权。必须在同一连接的写事务内复核，不能重新打开资料库。
		if err := checkAgentAccess(tx.Dir); err != nil {
			return err
		}
		var err error
		data, err = NewMemory(tx).projectTool(ctx, project, "propose_project_memory", input)
		return err
	})
	return data, err
}

func (req agentRequest) writeContext(snapshot ProjectContext, out io.Writer) error {
	for {
		var payload []byte
		if req.command == "prompt" {
			payload = []byte(snapshot.Prompt())
		} else {
			encoded, err := json.Marshal(M{"ok": true, "data": snapshot})
			if err != nil {
				return err
			}
			payload = append(encoded, '\n')
		}
		if len(payload) <= req.budget {
			_, err := out.Write(payload)
			return err
		}
		if len(snapshot.Items) == 0 || (req.command == "prompt" && len(snapshot.Items) == 1 && snapshot.Goal == nil) {
			return errors.New("Budget too small for project metadata")
		}
		snapshot.Items = snapshot.Items[:len(snapshot.Items)-1]
		snapshot.Limited = true
		snapshot.Cursor = ""
	}
}
