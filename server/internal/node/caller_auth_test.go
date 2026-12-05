package node

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestResolveCallerBlocksSharedCompanionAndExecEnvSpoof(t *testing.T) {
	n, _ := runtimeNode(t)
	h := n.runtimes.add(nil)
	h.mu.Lock()
	h.ready = true
	h.pid = 2000
	h.hello = runtimeHello{Runtime: agyRuntimeID, Agent: agyAgent}
	h.hello.Caps.Assistant = true
	h.hello.Caps.SessionPIDAttest = true
	h.mu.Unlock()

	const (
		asstSID    = "agy-11111111-1111-1111-1111-111111111111"
		devSID     = "agy-22222222-2222-2222-2222-222222222222"
		releaseSID = "agy-33333333-3333-3333-3333-333333333333"
		releaseRaw = "33333333-3333-3333-3333-333333333333"
	)

	n.state.put(asstSID, sessionState{Launcher: "agy", RuntimeAssistant: true})
	n.runtimes.setSessionList(h, []proto.Session{
		{SessionID: asstSID, Assistant: true, Status: proto.StatusWorking},
		{SessionID: devSID, Status: proto.StatusWorking},
		{SessionID: releaseSID, Status: proto.StatusWorking},
	}, agyRowExtras{}, nil)

	// 虚拟进程树：
	// 2000 (companion)
	//   ├── 2100 (assistant worker -> asstSID) -> 2101 (shell)
	//   ├── 2200 (agent worker -> devSID) -> 2201 (shell executing `exec env ANTIGRAVITY_CONVERSATION_ID=<releaseRaw>`)
	//   ├── 2300 (agent worker -> releaseSID) -> 2301 (shell)
	//   └── 2400 (unregistered pool child under companion)
	// 9001 (detached setsid process, PPID=1)
	parents := map[int]int{
		2100: 2000, 2101: 2100,
		2200: 2000, 2201: 2200,
		2300: 2000, 2301: 2300,
		2400: 2000,
		9001: 1,
	}
	parent := func(pid int) (int, error) {
		if p, ok := parents[pid]; ok {
			return p, nil
		}
		return 1, nil
	}

	// 注入 /proc/<pid>/environ 模拟攻击者在 2201 与 2400 上执行 exec env 覆写环境变量
	origEnv := paneEnvOfPID
	t.Cleanup(func() { paneEnvOfPID = origEnv })
	paneEnvOfPID = func(pid int) map[string]string {
		switch pid {
		case 2201, 2400:
			return map[string]string{
				agyConversationEnv:   releaseRaw,
				"PERSONA_ASSISTANT":  "1",
				"PERSONA_SESSION_ID": asstSID,
			}
		default:
			return nil
		}
	}

	// 直接绑定 1:1 sessionPIDs（绕开 OS parentPID 仅用于虚拟 PID 测试）
	h.mu.Lock()
	h.sessionPIDs = map[string]sessionWorkerEntry{
		asstSID:    {pid: 2100, role: sessionWorkerRoleAssistant},
		devSID:     {pid: 2200, role: sessionWorkerRoleAgent},
		releaseSID: {pid: 2300, role: sessionWorkerRoleAgent},
	}
	h.assistantPIDs = map[string]int{asstSID: 2100}
	h.mu.Unlock()

	ctx := context.Background()

	// 1. 攻击 1：普通 dev Agent (2201) 伪造 assistant=true + main session_id
	id := n.resolveCallerPID(ctx, 2201, nil, parent, sockRequest{
		Kind: "cli.call", Name: "agent_start", Assistant: true, SessionID: asstSID,
	})
	if id.Kind != callerAgent || id.SessionID != devSID || id.WorkerPID != 2200 {
		t.Fatalf("spoofed assistant from dev agent resolved to %+v, want callerAgent(%s)", id, devSID)
	}

	// 2. 攻击 2：普通 dev Agent (2201) 执行 exec env ANTIGRAVITY_CONVERSATION_ID=<releaseRaw> 冒充 release-manager
	id = n.resolveCallerPID(ctx, 2201, nil, parent, sockRequest{
		Kind: "cli.call", Name: "release_status", SessionID: releaseSID,
	})
	if id.Kind != callerAgent || id.SessionID != devSID {
		t.Fatalf("exec env spoof resolved to %+v, want locked to %s", id, devSID)
	}

	// 3. 攻击：未登记 1:1 worker 的 companion 子进程 (2400) 企图通过 runtimeMayName 或 env 冒充主会话或 release-manager
	id = n.resolveCallerPID(ctx, 2400, nil, parent, sockRequest{
		Kind: "cli.call", Name: "release_status", Assistant: true, SessionID: asstSID,
	})
	if id.Kind != callerUnattributed {
		t.Fatalf("unregistered companion child resolved to %+v, want callerUnattributed (fail-closed)", id)
	}

	// 4. 正向验证：主会话 worker (2101) 即使传错误 session_id 也被硬锁在 asstSID
	id = n.resolveCallerPID(ctx, 2101, nil, parent, sockRequest{
		Kind: "cli.call", Name: "agents_list", SessionID: devSID,
	})
	if id.Kind != callerAssistant || id.SessionID != asstSID || id.WorkerPID != 2100 {
		t.Fatalf("assistant worker resolved to %+v, want callerAssistant(%s)", id, asstSID)
	}

	// 5. 正向验证：release-manager worker (2301) 正确绑定 releaseSID
	id = n.resolveCallerPID(ctx, 2301, nil, parent, sockRequest{
		Kind: "cli.call", Name: "release_status",
	})
	if id.Kind != callerAgent || id.SessionID != releaseSID || id.WorkerPID != 2300 {
		t.Fatalf("release worker resolved to %+v, want callerAgent(%s)", id, releaseSID)
	}

	// 6. 攻击 6：setsid 双重 fork 脱离进程树 (9001, PPID=1) 且无 Operator Lease → Fail-Closed
	id = n.resolveCallerPID(ctx, 9001, nil, parent, sockRequest{
		Kind: "cli.call", Name: "release_status", Assistant: true, SessionID: asstSID, Operator: true,
	})
	if id.Kind != callerUnattributed {
		t.Fatalf("detached setsid process resolved to %+v, want callerUnattributed", id)
	}
}

func TestSetSessionPIDsEnforces1To1AndAncestry(t *testing.T) {
	n, _ := runtimeNode(t)
	h := n.runtimes.add(nil)
	myPID := os.Getpid()
	ppid := os.Getppid()
	if ppid <= 1 {
		t.Skip("ppid <= 1 in container environment")
	}
	h.mu.Lock()
	h.ready = true
	h.pid = ppid // 当前测试进程 myPID 是 ppid 的真子进程
	h.hello = runtimeHello{Runtime: agyRuntimeID, Agent: agyAgent}
	h.hello.Caps.Assistant = true
	h.hello.Caps.SessionPIDAttest = true
	h.mu.Unlock()

	const (
		sessA = "agy-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
		sessB = "agy-bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
		asst  = "agy-cccccccc-cccc-cccc-cccc-cccccccccccc"
	)
	n.state.put(asst, sessionState{Launcher: "agy", RuntimeAssistant: true})
	n.runtimes.setSessionList(h, []proto.Session{
		{SessionID: sessA, Status: proto.StatusWorking},
		{SessionID: sessB, Status: proto.StatusWorking},
		{SessionID: asst, Assistant: true, Status: proto.StatusWorking},
	}, agyRowExtras{}, nil)

	isAsst := func(id string) bool { return n.runtimeAssistantChat(h, id) }
	isAgent := func(id string) bool { return !n.isAssistantSession(id) && !n.runtimeAssistant(id) }

	// 1. 共享同一 PID 给两个会话（counts[pid] == 2）必须全部拒绝
	n.runtimes.setSessionPIDs(h, map[string]runtimeSessionPIDReport{
		sessA: {PID: myPID, Role: sessionWorkerRoleAgent},
		sessB: {PID: myPID, Role: sessionWorkerRoleAgent},
	}, isAsst, isAgent)
	if len(n.runtimes.sessionWorkers()) != 0 {
		t.Fatalf("shared worker PID accepted: %+v", n.runtimes.sessionWorkers())
	}

	// 2. agent 角色企图绑定主会话 ID 必须拒绝
	n.runtimes.setSessionPIDs(h, map[string]runtimeSessionPIDReport{
		asst: {PID: myPID, Role: sessionWorkerRoleAgent},
	}, isAsst, isAgent)
	if len(n.runtimes.sessionWorkers()) != 0 {
		t.Fatalf("agent role bound assistant session: %+v", n.runtimes.sessionWorkers())
	}

	// 3. 合法 1:1 绑定成功且记录 OS 进程身份
	n.runtimes.setSessionPIDs(h, map[string]runtimeSessionPIDReport{
		sessA: {PID: myPID, Role: sessionWorkerRoleAgent},
	}, isAsst, isAgent)
	workers := n.runtimes.sessionWorkers()
	if len(workers) != 1 || workers[0].session != sessA || workers[0].pid != myPID || workers[0].role != sessionWorkerRoleAgent {
		t.Fatalf("valid 1:1 worker = %+v", workers)
	}
}

func TestResolveCallerBlocksForgedPaneAndCodexFromUnattributed(t *testing.T) {
	n, _ := runtimeNode(t)
	thread := "10000000-0000-0000-0000-000000000001"
	n.codices = newCodexRegistry()
	n.codices.threads["c0de-10000000000000000000000000000001"] = codexSource{thread: thread, home: "/profiles/codex"}
	n.mu.Lock()
	n.panes = map[string]string{"w1:p1": "sess-live"}
	n.agents = map[string]host.Agent{"sess-live": {PaneID: "w1:p1"}}
	n.mu.Unlock()

	origEnv := paneEnvOfPID
	t.Cleanup(func() { paneEnvOfPID = origEnv })
	paneEnvOfPID = func(int) map[string]string { return nil }
	parent := func(int) (int, error) { return 1, nil }

	// 攻击 3 & 4：非目标 Pane 的进程伪造 HERDR_PANE 与 CODEX_THREAD_ID
	for _, req := range []sockRequest{
		{Kind: "cli.call", Name: "task_plan", Pane: "w1:p1"},
		{Kind: "cli.call", Name: "report_to_supervisor", Pane: "w1:p1", SessionID: "sess-live"},
		{Kind: "cli.call", Name: "task_plan", CodexThreadID: thread},
		{Kind: "cli.catalog", Pane: "w1:p1", CodexThreadID: thread, Assistant: true},
	} {
		id := n.resolveCallerPID(context.Background(), 9999, nil, parent, req)
		if id.Kind != callerUnattributed {
			t.Fatalf("forged req %+v resolved to %+v, want callerUnattributed", req, id)
		}
	}
}

func TestA2AMemoryTokenIsRandomAndPeerBound(t *testing.T) {
	n, _ := runtimeNode(t)
	provider, err := helloAt(t, n.runtimeSock, withInstance(dshHello(), "provider"))
	if err != nil {
		t.Fatal(err)
	}
	var t1, t2 struct{ Token string }
	if err := provider.peer.Call(t.Context(), "runtime.a2a_mcp", map[string]string{"session_id": "s-1"}, &t1); err != nil {
		t.Fatal(err)
	}
	if err := provider.peer.Call(t.Context(), "runtime.a2a_mcp", map[string]string{"session_id": "s-1"}, &t2); err != nil {
		t.Fatal(err)
	}
	if t1.Token == "" || t2.Token == "" || t1.Token == t2.Token {
		t.Fatalf("expected distinct random 256-bit in-memory tokens, got %q and %q", t1.Token, t2.Token)
	}
	// 伪造的静态 hex 票据必须被拒绝
	forged := sockRequest{Kind: "mcp.call", SessionID: "s-1", A2AToken: "dsh:" + strings.Repeat("a", 64), Name: "a2a_get", Args: json.RawMessage(`{}`)}
	if res := n.scopedA2AMCP(t.Context(), forged).(proto.ToolResult); !res.IsError {
		t.Fatalf("forged token accepted: %+v", res)
	}
}

func TestOperatorLeaseFlowAndManagedTreeDenial(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX SID and SO_PEERCRED required")
	}
	n, hub := runtimeNode(t)
	ctx := t.Context()

	// 配置 hub 模拟批准 operator.authorize
	approved := true
	hub.mu.Lock()
	hub.answer = func(method string, params json.RawMessage) (any, error, bool) {
		if method == "operator.authorize" {
			return map[string]any{"allowed": approved}, nil, true
		}
		if method == "mcp.tools" {
			return map[string]any{"tools": []proto.Tool{{Name: "agents_list"}, {Name: "release_status"}}, "revision": "1"}, nil, true
		}
		if method == "mcp.call" {
			return proto.TextResult(`{"ok":true}`, false), nil, true
		}
		return nil, nil, false
	}
	hub.mu.Unlock()

	ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "op.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go n.serveSock(ctx, c)
		}
	}()

	sendSock := func(req map[string]any) map[string]any {
		t.Helper()
		c, err := net.Dial("unix", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		b, _ := json.Marshal(req)
		_, _ = c.Write(append(b, '\n'))
		var out map[string]any
		if err := json.NewDecoder(c).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. 未认证直接调 cli.catalog → Fail-Closed 拒绝
	unauth := sendSock(map[string]any{"kind": "cli.catalog"})
	if unauth["error"] == nil {
		t.Fatalf("unauthenticated terminal allowed cli.catalog: %+v", unauth)
	}

	// 2. Owner 拒绝时 login 失败且不签发 Lease
	approved = false
	denied := sendSock(map[string]any{"kind": "operator.auth.login", "ttl_seconds": 600})
	if denied["ok"] != false || denied["kind"] != proto.ToolErrorDeclined {
		t.Fatalf("declined login = %+v", denied)
	}

	// 3. Owner 批准后签发绑定当前 SID 的内存态 Lease，后续 cli.catalog & cli.call 放行
	approved = true
	okResp := sendSock(map[string]any{"kind": "operator.auth.login", "ttl_seconds": 600})
	if okResp["ok"] != true || okResp["lease_id"] == "" {
		t.Fatalf("approved login = %+v", okResp)
	}
	status := sendSock(map[string]any{"kind": "operator.auth.status"})
	if status["authenticated"] != true {
		t.Fatalf("status after login = %+v", status)
	}
	cat := sendSock(map[string]any{"kind": "cli.catalog"})
	if cat["caller"] != "operator" || cat["error"] != nil {
		t.Fatalf("catalog after login = %+v", cat)
	}

	// 4. Logout 立即吊销 Lease，再次访问回到 Fail-Closed
	logout := sendSock(map[string]any{"kind": "operator.auth.logout"})
	if logout["revoked"] != true {
		t.Fatalf("logout = %+v", logout)
	}
	afterLogout := sendSock(map[string]any{"kind": "cli.catalog"})
	if afterLogout["error"] == nil {
		t.Fatalf("catalog allowed after logout: %+v", afterLogout)
	}

	// 5. 处于托管会话进程树内（模拟当前进程为 assistant worker）禁止调用 operator.auth.login
	n.mu.Lock()
	n.procs["asst-1"] = &assistantProc{id: "asst-1", cmd: &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}}
	n.mu.Unlock()
	inTree := sendSock(map[string]any{"kind": "operator.auth.login", "ttl_seconds": 600})
	if inTree["ok"] != false || inTree["kind"] != proto.ToolErrorDeclined {
		t.Fatalf("managed session tree allowed operator login: %+v", inTree)
	}
	n.mu.Lock()
	delete(n.procs, "asst-1")
	n.mu.Unlock()

	// 6. 过期 Lease 自动失效
	sid, err := osproc.SessionID(os.Getpid())
	if err == nil && sid > 0 {
		n.operatorLeases.put(operatorLease{ID: "expired", SID: sid, ExpiresAt: time.Now().Add(-time.Second)}, time.Now())
		if _, ok := n.matchOperatorLease(os.Getpid()); ok {
			t.Fatal("expired operator lease matched")
		}
	}
}

func TestResolveCallerBlocksSelfEnvSpoofOfCodexAndPane(t *testing.T) {
	n, _ := runtimeNode(t)
	origLineage := nodeLineage
	t.Cleanup(func() { nodeLineage = origLineage })
	nodeLineage = func() []int { return nil }

	victimThread := "10000000-0000-0000-0000-000000000001"
	victimPub := "c0de-10000000000000000000000000000001"
	n.codices = newCodexRegistry()
	n.codices.threads[victimPub] = codexSource{thread: victimThread, home: "/profiles/codex"}

	n.mu.Lock()
	n.panes = map[string]string{
		"w1:p1": "sess-release-victim",
		"w2:p2": "sess-attacker-pane",
		"w3:p3": victimPub,
	}
	n.agents = map[string]host.Agent{
		"sess-release-victim": {PaneID: "w1:p1", ForegroundPID: 5100},
		"sess-attacker-pane":  {PaneID: "w2:p2", ForegroundPID: 5200},
		victimPub:             {PaneID: "w3:p3", Agent: "codex"},
	}
	n.codexPanePIDs = map[string]codexPanePID{
		"w3:p3": {pid: 5300},
	}
	n.mu.Unlock()

	envs := map[int]map[string]string{
		// 1. 脱离进程树（setsid，PPID=1）的攻击进程自身携带受害者 CODEX_THREAD_ID
		9101: {"CODEX_THREAD_ID": victimThread},
		// 2. 脱离进程树（setsid，PPID=1）的攻击进程自身携带受害者 HERDR_PANE_ID
		9102: {herdrPaneEnv: "w1:p1"},
		// 3. 脱离进程树（setsid，PPID=1）的攻击进程自身携带受害者 ORCA_PANE_ID
		9103: {orcaPaneEnv: "w1:p1"},
		// 4. 位于 w2:p2（内核 PID 5200）内的攻击子进程伪造 w1:p1 与受害 Codex 线程 env
		5201: {herdrPaneEnv: "w1:p1", "CODEX_THREAD_ID": victimThread},
		// 5. 真正位于 w3:p3（内核 Codex PID 5300）内的子进程
		5301: {herdrPaneEnv: "w3:p3", "CODEX_THREAD_ID": victimThread},
	}
	origEnv := paneEnvOfPID
	t.Cleanup(func() { paneEnvOfPID = origEnv })
	paneEnvOfPID = func(pid int) map[string]string { return envs[pid] }

	parents := map[int]int{
		5201: 5200,
		5301: 5300,
	}
	parent := func(pid int) (int, error) {
		if p, ok := parents[pid]; ok {
			return p, nil
		}
		return 1, nil
	}

	// 脱离进程树伪造 CODEX_THREAD_ID / HERDR_PANE_ID / ORCA_PANE_ID 必须全部 Fail-Closed
	for _, tc := range []struct {
		name string
		pid  int
		req  sockRequest
	}{
		{"setsid codex env", 9101, sockRequest{Kind: "cli.call", Name: "release_status", CodexThreadID: victimThread}},
		{"setsid codex env no req field", 9101, sockRequest{Kind: "cli.catalog"}},
		{"setsid herdr pane env", 9102, sockRequest{Kind: "cli.call", Name: "release_status", Pane: "w1:p1"}},
		{"setsid herdr pane env no req field", 9102, sockRequest{Kind: "cli.catalog"}},
		{"setsid orca pane env", 9103, sockRequest{Kind: "cli.call", Name: "release_status", Pane: "w1:p1"}},
	} {
		id := n.resolveCallerPID(context.Background(), tc.pid, nil, parent, tc.req)
		if id.Kind != callerUnattributed {
			t.Fatalf("%s: resolved to %+v, want callerUnattributed", tc.name, id)
		}
	}

	// w2:p2 内部子进程即使在自身 env 与请求里伪造 w1:p1 与受害 Codex 线程，仍必须锁死在 sess-attacker-pane
	inOtherPane := n.resolveCallerPID(context.Background(), 5201, nil, parent, sockRequest{
		Kind:          "cli.call",
		Name:          "release_status",
		Pane:          "w1:p1",
		CodexThreadID: victimThread,
	})
	if inOtherPane.Kind != callerAgent || inOtherPane.SessionID != "sess-attacker-pane" {
		t.Fatalf("w2:p2 spoof resolved to %+v, want locked to sess-attacker-pane", inOtherPane)
	}

	// 合法 --no-daemon Codex Pane（内核 PID 5300 -> 子进程 5301）正确解析到 victimPub
	legitCodex := n.resolveCallerPID(context.Background(), 5301, nil, parent, sockRequest{
		Kind:          "cli.call",
		Name:          "todo_decisions",
		Pane:          "w3:p3",
		CodexThreadID: victimThread,
	})
	if legitCodex.Kind != callerAgent || legitCodex.SessionID != victimPub {
		t.Fatalf("legitimate codex pane child resolved to %+v, want %q", legitCodex, victimPub)
	}
}

// 编译检查：确保未引入未使用导入
var _ = rpc.New
