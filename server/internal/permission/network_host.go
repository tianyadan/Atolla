package permission

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

var urlInCommandRe = regexp.MustCompile(`(?i)https?://[^\s'"\\]+`)

// IsNetworkToolAction reports whether this action needs network permission checks.
func IsNetworkToolAction(a ToolAction) bool {
	if a.ActionType == ActionNetworkRead || a.ActionType == ActionNetworkWrite {
		return true
	}
	if a.ToolName == "WebFetch" || a.ToolName == "WebSearch" || a.ToolName == "Browser" {
		return true
	}
	if a.ToolName == "Bash" || a.ActionType == ActionShellExec {
		return ExtractNetworkHost(a) != ""
	}
	return false
}

// ExtractNetworkHost returns a hostname from URL args or curl/wget-style commands.
func ExtractNetworkHost(a ToolAction) string {
	if a.Args != nil {
		if u, _ := a.Args["url"].(string); strings.TrimSpace(u) != "" {
			if h := hostFromURL(u); h != "" {
				return h
			}
		}
	}
	if h := hostFromURL(a.Command); h != "" {
		return h
	}
	cmd := a.Command
	if cmd == "" && a.Args != nil {
		cmd, _ = a.Args["command"].(string)
	}
	if m := urlInCommandRe.FindString(cmd); m != "" {
		return hostFromURL(m)
	}
	return ""
}

func hostFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// 无 scheme 时仅接受「像域名/IP」的串，避免 ls/Shell/StrReplace 被当成 host
	if !strings.Contains(raw, "://") {
		if !looksLikeHostname(raw) {
			return ""
		}
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	h := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if !looksLikeHostname(h) {
		return ""
	}
	return h
}

// looksLikeHostname 拒绝纯单词工具名/命令（shell、ls、strreplace）。
func looksLikeHostname(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "" || strings.ContainsAny(h, " /\\") {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return true
	}
	// 至少含一个点（example.com）或显式 localhost
	if h == "localhost" {
		return true
	}
	return strings.Contains(h, ".")
}
