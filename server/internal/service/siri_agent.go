package service

import (
	"context"
	"fmt"
	"strings"

	"atolla/server/internal/store"
)

// SiriAgentReply 是 Relay 与 App Intents 共用的稳定响应结构。
type SiriAgentReply struct {
	Answer         string `json:"answer"`
	ConversationID int64  `json:"conversation_id"`
	ReplyMs        int    `json:"reply_ms"`
}

// AskSiriAgent 使用设置页指定的数字员工，并维持独立于 PC 主对话的 Siri 上下文。
func (s *Service) AskSiriAgent(ctx context.Context, question string) (any, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return nil, fmt.Errorf("question required")
	}
	settings, err := s.Store.GetSiriAgentSettings(ctx)
	if err != nil {
		return nil, err
	}
	if settings.AgentID <= 0 {
		return nil, fmt.Errorf("siri default agent not configured")
	}
	agent, err := s.Store.GetManagedAgent(ctx, settings.AgentID)
	if err != nil || agent == nil {
		return nil, fmt.Errorf("siri default agent not found")
	}
	conversationID, err := s.Store.EnsureSiriConversation(ctx, agent.ID)
	if err != nil {
		return nil, err
	}

	occ, _ := s.Store.GetOccupancy(ctx, agent.ID)
	if OccupancyBlocksUserChat(occ) {
		return nil, &OccupancyBusyError{Occ: occ}
	}
	_ = s.Store.ClearOccupancy(ctx, agent.ID)
	if err := s.TryAcquireOccupancy(ctx, store.Occupancy{
		AgentID: agent.ID, SourceType: SourceDirect, SourceID: "siri",
		SourceName: "Siri", TaskName: truncate(question, 120),
	}); err != nil {
		return nil, err
	}
	defer s.ReleaseOccupancy(context.WithoutCancel(ctx), agent.ID)

	message, err := s.askManagedCore(ctx, agent, conversationID, question, askCoreOpts{
		bindMainConv: false,
	}, nil)
	if err != nil {
		return nil, err
	}
	if message == nil || strings.TrimSpace(message.Content) == "" {
		return nil, fmt.Errorf("siri agent returned empty answer")
	}
	return SiriAgentReply{
		Answer:         message.Content,
		ConversationID: conversationID,
		ReplyMs:        message.ReplyMs,
	}, nil
}
