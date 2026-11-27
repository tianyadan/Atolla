package remotebridge

import (
	"fmt"
	"strings"
)

// handleSiriAgentAsk 保留 receptionist.ask 协议名，内部已与旧前台访客功能解耦。
func handleSiriAgentAsk(ec *ExecContext) (any, error) {
	if ec.Runtime == nil {
		return nil, fmt.Errorf("agent runtime not configured")
	}
	question, _ := ec.Payload["question"].(string)
	question = strings.TrimSpace(question)
	if question == "" {
		return nil, fmt.Errorf("question required")
	}
	return ec.Runtime.AskSiriAgent(ec.Context, question)
}
