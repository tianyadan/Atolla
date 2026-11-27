package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// GenericAsk 用任意本机 CLI 跑一轮问答(兼容无 session 的调用方)。
func GenericAsk(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn) (string, int, error) {
	return GenericAskMeta(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, nil, "")
}

// GenericAskMeta 同 GenericAsk，支持 Cursor --resume 与 session/usage 回调。
// history 保留参数以兼容旧调用；v0.2.18 起调用方应传空，由引擎 resume 维护上下文。
// extraEnv：AVATAR_CONV_ID 等，挂到引擎进程供 hook 继承，避免同工作区串台。
func GenericAskMeta(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, resumeSession string, extraEnv ...string) (string, int, error) {
	return genericAsk(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, onMeta, nil, resumeSession, false, "", extraEnv)
}

// GenericAskMetaPhase 同 GenericAskMeta，并转发 Cursor 原生运行阶段。
// model 非空时传 --model。
func GenericAskMetaPhase(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, onPhase PhaseFn, resumeSession, model string, extraEnv ...string) (string, int, error) {
	return genericAsk(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, onMeta, onPhase, resumeSession, false, model, extraEnv)
}

// GenericAskMetaTrusted 在用户已确认工作区信任后，为 Cursor Agent 附加 --trust 再执行。
func GenericAskMetaTrusted(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, resumeSession string, extraEnv ...string) (string, int, error) {
	return genericAsk(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, onMeta, nil, resumeSession, true, "", extraEnv)
}

// GenericAskMetaTrustedPhase 同 GenericAskMetaTrusted，并转发 Cursor 原生运行阶段。
func GenericAskMetaTrustedPhase(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, onPhase PhaseFn, resumeSession, model string, extraEnv ...string) (string, int, error) {
	return genericAsk(ctx, bin, dir, systemPrompt, question, history, onChunk, timeout, onActivity, onMeta, onPhase, resumeSession, true, model, extraEnv)
}

// IsCursorWorkspaceTrustRequired 判断 CLI 是否因工作区未信任而中止（无交互模式无法自行确认）。
func IsCursorWorkspaceTrustRequired(msg string) bool {
	return strings.Contains(msg, "Workspace Trust Required")
}

// CursorCLIArgs 构造 agent 打印模式参数。trust 为真时只追加 --trust，不使用 --yolo / -f。
// model 非空时追加 --model（在 prompt 前）。
func CursorCLIArgs(prompt, resume, mode string, trust bool, model string) []string {
	args := make([]string, 0, 10)
	if trust {
		args = append(args, "--trust")
	}
	switch mode {
	case "stream-json":
		// 流式 JSON：中途已有 assistant/result 行，收尾解析失败时仍能取回正文。
		args = append(args, "-p", "--output-format", "stream-json")
	case "json":
		args = append(args, "-p", "--output-format", "json")
	case "text":
		args = append(args, "-p")
	}
	if rs := strings.TrimSpace(resume); rs != "" {
		args = append(args, "--resume", rs)
	}
	if m := strings.TrimSpace(model); m != "" {
		args = append(args, "--model", m)
	}
	return append(args, prompt)
}

func cursorArgsForContext(ctx context.Context, prompt, resume, mode string, trust bool, model string) []string {
	args := CursorCLIArgs(prompt, resume, mode, trust, model)
	if RestrictedTools(ctx) {
		// Cursor 的 ask 模式是只读问答；stream 和回退路径必须使用同一模式。
		args = append(args[:len(args)-1], "--mode", "ask", args[len(args)-1])
	}
	return args
}

func genericAsk(ctx context.Context, bin, dir, systemPrompt, question, history string, onChunk func(string), timeout time.Duration, onActivity ActivityFn, onMeta MetaFn, onPhase PhaseFn, resumeSession string, trust bool, model string, extraEnv []string) (string, int, error) {
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	userInput := strings.TrimSpace(history)
	if userInput != "" {
		userInput += "\n\n"
	}
	userInput += question
	prompt := userInput
	if systemPrompt != "" {
		prompt = "【系统规则】\n" + systemPrompt + "\n\n【用户】\n" + userInput
	}

	if onActivity != nil {
		name := filepath.Base(bin)
		if name == "" {
			name = "agent"
		}
		onActivity(Activity{Tool: name, Summary: name + " 执行中…"})
	}

	start := time.Now()
	// 先真流式读 stream-json：中途 assistant 行立刻 onChunk，避免命令已展示而思考压到收尾。
	text, meta, streamErr := runCursorStreamJSON(cctx, bin, dir, cursorArgsForContext(ctx, prompt, resumeSession, "stream-json", trust, model), onChunk, onMeta, onPhase, extraEnv)
	if streamErr != nil && IsCursorWorkspaceTrustRequired(streamErr.Error()) {
		return "", int(time.Since(start).Milliseconds()), streamErr
	}
	if strings.TrimSpace(text) != "" {
		if onMeta != nil && (meta.SessionID != "" || meta.InputTokens > 0 || meta.OutputTokens > 0) {
			onMeta(meta)
		}
		return text, int(time.Since(start).Milliseconds()), nil
	}

	// 回退：整包跑 json/text；任务完成后 CLI 常在写出 result 后又因 JSON.parse 失败退出。
	var lastErr error
	var out string
	fallbackModes := []string{"json", "text", "bare"}
	if RestrictedTools(ctx) {
		// Leader 不能退回无 -p 的交互模式，避免占住请求或改变只读行为。
		fallbackModes = []string{"json", "text"}
	}
	for _, mode := range fallbackModes {
		out, lastErr = runOnce(cctx, bin, dir, cursorArgsForContext(ctx, prompt, resumeSession, mode, trust, model), extraEnv)
		if lastErr != nil && IsCursorWorkspaceTrustRequired(lastErr.Error()) {
			return "", int(time.Since(start).Milliseconds()), lastErr
		}
		if ans, m, ok := cursorAnswer(out); ok {
			ans, ms := deliverCursor(ans, m, onChunk, onMeta, start)
			return ans, ms, nil
		}
		if lastErr == nil {
			ans, m := ParseCursorPrintOutput(out)
			ans = stripCursorJSONParseNoise(ans)
			if strings.TrimSpace(ans) == "" {
				ans = strings.TrimSpace(out)
			}
			ans, ms := deliverCursor(ans, m, onChunk, onMeta, start)
			return ans, ms, nil
		}
	}
	if streamErr != nil {
		return "", int(time.Since(start).Milliseconds()), streamErr
	}
	return "", int(time.Since(start).Milliseconds()), lastErr
}

// runCursorStreamJSON 边读边推送 assistant；result 优先作为最终落库正文。
func runCursorStreamJSON(
	ctx context.Context, bin, dir string, args []string,
	onChunk func(string), onMeta MetaFn, onPhase PhaseFn, extraEnv []string,
) (string, RunMeta, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	AttachKillable(cmd)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = CLIChildEnv(CleanEnv(os.Environ()), "cursor")
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", RunMeta{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", RunMeta{}, err
	}

	var meta RunMeta
	var streamed strings.Builder
	lastAssist := ""
	result := ""
	sawResult := false

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]interface{}
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if onPhase != nil {
			if phase, ok := ParseCursorPhase([]byte(line)); ok {
				onPhase(phase)
			}
		}
		if sid := ExtractSessionID(m); sid != "" {
			meta.SessionID = sid
		}
		fillCursorUsage(&meta, m)
		if onMeta != nil && (meta.SessionID != "" || meta.InputTokens > 0 || meta.OutputTokens > 0) {
			onMeta(meta)
		}
		switch strAny(m["type"]) {
		case "thinking":
			// 思考增量：onPhase 已标 thinking，走 reasoning 折叠区，不进正文/落库
			if piece := cursorThinkingDelta(m); piece != "" && onChunk != nil {
				onChunk(piece)
			}
		case "assistant":
			piece := cursorAssistantText(m)
			if piece == "" {
				continue
			}
			delta := cursorAssistDelta(lastAssist, piece)
			if delta == "" {
				lastAssist = piece
				continue
			}
			// 跨多条 assistant：终稿已在前文出现过则不再整段重放
			if cursorAlreadyStreamed(streamed.String(), piece) {
				lastAssist = piece
				continue
			}
			if lastAssist != "" && !strings.HasPrefix(piece, lastAssist) {
				if onChunk != nil {
					onChunk("\n")
				}
				streamed.WriteByte('\n')
			}
			lastAssist = piece
			if onChunk != nil {
				onChunk(delta)
			}
			streamed.WriteString(delta)
		case "result", "":
			if r, ok := m["result"].(string); ok {
				result = r
				sawResult = true
			}
		}
	}
	_ = sc.Err()
	runErr := cmd.Wait()

	final := strings.TrimSpace(result)
	if final == "" {
		final = strings.TrimSpace(streamed.String())
	}
	final = stripCursorJSONParseNoise(final)

	// result 相对已推送正文的增量；已覆盖 / 仅「前面多说明」时不整段补推，避免 PC/移动重复全文
	if sawResult && final != "" && onChunk != nil {
		if extra := cursorResultAppend(streamed.String(), final); extra != "" {
			onChunk(extra)
			streamed.WriteString(extra)
		}
	}

	if runErr != nil && final == "" {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		return "", meta, fmt.Errorf("%s: %s", bin, msg)
	}
	return final, meta, nil
}

// cursorThinkingDelta 取出 Cursor stream-json thinking delta 正文。
func cursorThinkingDelta(m map[string]interface{}) string {
	if m == nil {
		return ""
	}
	subtype := strAny(m["subtype"])
	if subtype != "" && subtype != "delta" {
		return ""
	}
	if t := strings.TrimSpace(strAny(m["text"])); t != "" {
		return t
	}
	if t := strings.TrimSpace(strAny(m["thinking"])); t != "" {
		return t
	}
	if delta, _ := m["delta"].(map[string]interface{}); delta != nil {
		if t := strings.TrimSpace(strAny(delta["text"])); t != "" {
			return t
		}
		if t := strings.TrimSpace(strAny(delta["thinking"])); t != "" {
			return t
		}
	}
	return ""
}

// cursorAssistDelta 若 CLI 重复推送「越来越长」的同一段，只吐增量。
func cursorAssistDelta(prev, next string) string {
	if next == "" || next == prev {
		return ""
	}
	if prev != "" && strings.HasPrefix(next, prev) {
		return next[len(prev):]
	}
	// 已推送正文已包含本段 → 跳过
	if prev != "" && strings.Contains(prev, next) {
		return ""
	}
	// 新段把旧段整段吞在末尾（常见：过程说明 + 已推送的结论）→ 勿整段重放
	if prev != "" && strings.HasSuffix(next, prev) {
		return ""
	}
	// 空白差异下的「过程 + 旧结论」
	if prev != "" && cursorMostlyCovered(prev, next) {
		return ""
	}
	return next
}

// cursorCollapseWS 压空白，便于跨换行/多空格比对同一段正文。
func cursorCollapseWS(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range strings.TrimSpace(s) {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// cursorMostlyCovered 判断 needle 是否已基本出现在 haystack（含空白折叠、略去前缀/尾标点）。
func cursorMostlyCovered(needle, haystack string) bool {
	n, h := cursorCollapseWS(needle), cursorCollapseWS(haystack)
	if n == "" || h == "" {
		return false
	}
	if strings.Contains(h, n) {
		return true
	}
	if len(n) < 32 {
		return false
	}
	minKeep := len(n) * 3 / 4
	if minKeep < 32 {
		minKeep = 32
	}
	// 去掉少量前缀/尾部后再找（应对句末标点不一致）
	for cut := 0; len(n)-cut >= minKeep; cut++ {
		if strings.Contains(h, n[cut:]) {
			return true
		}
	}
	for trim := 1; len(n)-trim >= minKeep && trim <= 8; trim++ {
		if strings.Contains(h, n[:len(n)-trim]) {
			return true
		}
	}
	return false
}

// cursorAlreadyStreamed 本段 assistant 终稿是否已在流式正文里出现过。
func cursorAlreadyStreamed(streamed, piece string) bool {
	piece = strings.TrimSpace(piece)
	if piece == "" || strings.TrimSpace(streamed) == "" {
		return false
	}
	if len(piece) >= 32 && strings.Contains(streamed, piece) {
		return true
	}
	return cursorMostlyCovered(piece, streamed)
}

// cursorResultAppend 计算 result 相对已流式正文还需补推的内容。
// 典型重复：流式已是结论 A，result 是「过程说明 + A」时再整段 onChunk 会变成 A + 过程 + A。
func cursorResultAppend(prev, final string) string {
	prev = strings.TrimSpace(prev)
	final = strings.TrimSpace(final)
	if final == "" || final == prev {
		return ""
	}
	if prev == "" {
		return final
	}
	// 流式已包含完整 result
	if strings.Contains(prev, final) {
		return ""
	}
	// result 是流式加长版 → 只补尾巴
	if strings.HasPrefix(final, prev) {
		return final[len(prev):]
	}
	// 流式已是 result 的后缀（result 前面多了过程/说明）→ 不补，落库仍用 final
	if strings.HasSuffix(final, prev) {
		return ""
	}
	// 流式末尾已带上 result
	if strings.HasSuffix(prev, final) {
		return ""
	}
	// 空白/标点不一致时的「过程说明 + 近似结论」→ 勿整段补推
	if cursorMostlyCovered(prev, final) {
		// 短进度句被长终稿包含：仍须补推终稿，否则前端只剩命令气泡、刷新才见回复
		if len([]rune(final)) > len([]rune(prev))+80 {
			return "\n" + final
		}
		return ""
	}
	// result 尾段已在流式中出现过（常见：改动/提交说明又整节回来）→ 不补
	if cursorAlreadyStreamed(prev, final) {
		return ""
	}
	// 高重叠时禁止「\n+全文」兜底，否则 PC 必现重复章节
	if cursorOverlapRatio(prev, final) >= 0.55 {
		return ""
	}
	return "\n" + final
}

// cursorOverlapRatio 粗估两段重叠比例（按较短串）。
func cursorOverlapRatio(a, b string) float64 {
	a, b = cursorCollapseWS(a), cursorCollapseWS(b)
	if a == "" || b == "" {
		return 0
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	if strings.Contains(long, short) {
		return 1
	}
	// 取 short 中段探测
	step := 24
	if len(short) < step*2 {
		return 0
	}
	hits := 0
	total := 0
	for i := 0; i+step <= len(short); i += step {
		total++
		if strings.Contains(long, short[i:i+step]) {
			hits++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(hits) / float64(total)
}

// deliverCursor 把解析后的正文交给调用方，并回传 session/usage。
func deliverCursor(text string, meta RunMeta, onChunk func(string), onMeta MetaFn, start time.Time) (string, int) {
	if onMeta != nil && (meta.SessionID != "" || meta.InputTokens > 0 || meta.OutputTokens > 0) {
		onMeta(meta)
	}
	text = strings.TrimSpace(text)
	if onChunk != nil && text != "" {
		onChunk(text)
	}
	return text, int(time.Since(start).Milliseconds())
}

// ParseCursorPrintOutput 解析 agent -p --output-format json 的结果行；非 JSON 则全文当正文。
func ParseCursorPrintOutput(raw string) (text string, meta RunMeta) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", meta
	}
	// 可能多行：取最后一段像 JSON 的对象
	lines := strings.Split(raw, "\n")
	var lastObj string
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "{") && strings.HasSuffix(l, "}") {
			lastObj = l
			break
		}
	}
	if lastObj == "" && strings.HasPrefix(raw, "{") {
		lastObj = raw
	}
	if lastObj == "" {
		return raw, meta
	}
	var m map[string]interface{}
	if json.Unmarshal([]byte(lastObj), &m) != nil {
		return raw, meta
	}
	if sid := ExtractSessionID(m); sid != "" {
		meta.SessionID = sid
	}
	if r, ok := m["result"].(string); ok {
		text = r
	}
	if u, _ := m["usage"].(map[string]interface{}); u != nil {
		meta.InputTokens = jsonInt64(u["inputTokens"])
		if meta.InputTokens == 0 {
			meta.InputTokens = jsonInt64(u["input_tokens"])
		}
		meta.OutputTokens = jsonInt64(u["outputTokens"])
		if meta.OutputTokens == 0 {
			meta.OutputTokens = jsonInt64(u["output_tokens"])
		}
		meta.CacheRead = jsonInt64(u["cacheReadTokens"])
		if meta.CacheRead == 0 {
			meta.CacheRead = jsonInt64(u["cache_read_input_tokens"])
		}
		meta.CacheWrite = jsonInt64(u["cacheWriteTokens"])
	}
	// 无逐步事件时退回单次 usage；NormalizeRunMetaContext 会再按窗口校正。
	if meta.UsedTokens <= 0 {
		meta.UsedTokens, _ = EstimateTurnOccupancy(meta.InputTokens, meta.CacheRead, meta.ContextWindow)
	}
	meta.Estimated = true
	if text == "" {
		text = raw
	}
	return text, meta
}

// cursorAnswer 从 Cursor stdout 取出已完成的回复。
// 进程在写出 result 之后因 JSON.parse 失败退出时，stdout 里仍有这段正文。
func cursorAnswer(raw string) (string, RunMeta, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", RunMeta{}, false
	}
	var meta RunMeta
	var assistant strings.Builder
	result := ""
	sawResult := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]interface{}
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if sid := ExtractSessionID(m); sid != "" {
			meta.SessionID = sid
		}
		fillCursorUsage(&meta, m)
		switch strAny(m["type"]) {
		case "assistant":
			if t := cursorAssistantText(m); t != "" {
				if assistant.Len() > 0 {
					assistant.WriteByte('\n')
				}
				assistant.WriteString(t)
			}
		case "result", "":
			if r, ok := m["result"].(string); ok {
				result = r
				sawResult = true
			}
		}
	}
	if sawResult && strings.TrimSpace(result) != "" {
		return stripCursorJSONParseNoise(result), meta, true
	}
	if assistant.Len() > 0 {
		return stripCursorJSONParseNoise(assistant.String()), meta, true
	}
	if sawResult {
		return "", meta, true
	}
	return "", meta, false
}

// cursorAssistantText 取 stream-json assistant 事件里的文本块。
func cursorAssistantText(m map[string]interface{}) string {
	msg, _ := m["message"].(map[string]interface{})
	if msg == nil {
		return ""
	}
	parts, _ := msg["content"].([]interface{})
	var b strings.Builder
	for _, it := range parts {
		part, _ := it.(map[string]interface{})
		if part == nil || strAny(part["type"]) != "text" {
			continue
		}
		if t, _ := part["text"].(string); t != "" {
			b.WriteString(t)
		}
	}
	return b.String()
}

// fillCursorUsage 从 stream 事件填本轮 token。
// 注意：Cursor result.usage 常为「多轮工具循环合计」，≠ 当前上下文占用；
// UsedTokens 只取单步峰值（更接近真实 occupancy），Input/Output 仍跟最新事件（供任务消耗统计）。
func fillCursorUsage(meta *RunMeta, m map[string]interface{}) {
	u, _ := m["usage"].(map[string]interface{})
	if u == nil || meta == nil {
		return
	}
	in := jsonInt64(u["inputTokens"])
	if in == 0 {
		in = jsonInt64(u["input_tokens"])
	}
	out := jsonInt64(u["outputTokens"])
	if out == 0 {
		out = jsonInt64(u["output_tokens"])
	}
	cr := jsonInt64(u["cacheReadTokens"])
	if cr == 0 {
		cr = jsonInt64(u["cache_read_input_tokens"])
	}
	cw := jsonInt64(u["cacheWriteTokens"])
	if cw == 0 {
		cw = jsonInt64(u["cache_write_input_tokens"])
	}
	if in != 0 {
		meta.InputTokens = in
	}
	if out != 0 {
		meta.OutputTokens = out
	}
	if cr != 0 {
		meta.CacheRead = cr
	}
	if cw != 0 {
		meta.CacheWrite = cw
	}
	step, _ := EstimateTurnOccupancy(in, cr, meta.ContextWindow)
	typ := strAny(m["type"])
	// result 上的合计用量若明显高于已观测单步峰值，视为 loop 聚合，不覆盖占用。
	if typ == "result" && meta.UsedTokens > 0 && step > meta.UsedTokens*3/2 {
		meta.Estimated = true
		return
	}
	if step > meta.UsedTokens {
		meta.UsedTokens = step
	}
	meta.Estimated = true
}

// stripCursorJSONParseNoise 去掉 CLI 收尾时打出的 JSON.parse SyntaxError 行。
func stripCursorJSONParseNoise(s string) string {
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	for _, ln := range lines {
		trim := strings.TrimSpace(ln)
		if strings.Contains(trim, "Expected double-quoted property name in JSON") {
			continue
		}
		if strings.HasPrefix(trim, "SyntaxError:") && strings.Contains(trim, "JSON") {
			continue
		}
		kept = append(kept, ln)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func runOnce(ctx context.Context, bin, dir string, args []string, extraEnv []string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	AttachKillable(cmd)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = CLIChildEnv(CleanEnv(os.Environ()), "cursor")
	if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		// 非 0 退出仍带回 stdout：Cursor 可能已写出 result，随后才在收尾 JSON.parse 失败。
		return stdout.String(), fmt.Errorf("%s: %s", bin, msg)
	}
	s := stdout.String()
	if strings.TrimSpace(s) == "" {
		s = stderr.String()
	}
	return s, nil
}
