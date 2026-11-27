package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	AgentMCPStateEnabled  = "enabled"
	AgentMCPStateDisabled = "disabled"
	AgentMCPStateRemoved  = "removed"
)

// AgentMCPPolicy 只保存数字员工的使用决策，不复制 MCP 命令、环境变量或密钥。
type AgentMCPPolicy struct {
	AgentID   int64     `json:"agent_id"`
	Engine    string    `json:"engine"`
	MCPName   string    `json:"mcp_name"`
	State     string    `json:"state"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) EnsureAgentMCPSchema(ctx context.Context) error {
	return s.execDDL(ctx, `
		CREATE TABLE IF NOT EXISTS agent_mcp_policies (
		  agent_id   BIGINT       NOT NULL,
		  engine     VARCHAR(32)  NOT NULL,
		  mcp_name   VARCHAR(191) NOT NULL,
		  state      VARCHAR(16)  NOT NULL DEFAULT 'enabled',
		  created_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  updated_at DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
		  PRIMARY KEY (agent_id, engine, mcp_name),
		  CONSTRAINT fk_amp_agent FOREIGN KEY (agent_id) REFERENCES managed_agents(id) ON DELETE CASCADE
		) ENGINE=InnoDB`)
}

func normalizeAgentMCPState(state string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case AgentMCPStateEnabled:
		return AgentMCPStateEnabled, nil
	case AgentMCPStateDisabled:
		return AgentMCPStateDisabled, nil
	case AgentMCPStateRemoved:
		return AgentMCPStateRemoved, nil
	default:
		return "", fmt.Errorf("invalid MCP state")
	}
}

// ListAgentMCPPolicies 返回某个数字员工在当前引擎下的显式覆盖策略。
func (s *Store) ListAgentMCPPolicies(ctx context.Context, agentID int64, engine string) ([]AgentMCPPolicy, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT agent_id,engine,mcp_name,state,updated_at
		FROM agent_mcp_policies WHERE agent_id=? AND engine=? ORDER BY mcp_name`, agentID, strings.TrimSpace(engine))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentMCPPolicy, 0)
	for rows.Next() {
		var item AgentMCPPolicy
		if err := rows.Scan(&item.AgentID, &item.Engine, &item.MCPName, &item.State, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// SetAgentMCPPolicy 幂等保存 Agent 级 MCP 使用策略。
func (s *Store) SetAgentMCPPolicy(ctx context.Context, agentID int64, engine, name, state string) error {
	engine = strings.TrimSpace(engine)
	name = strings.TrimSpace(name)
	if agentID <= 0 || engine == "" || name == "" {
		return fmt.Errorf("invalid MCP policy target")
	}
	normalized, err := normalizeAgentMCPState(state)
	if err != nil {
		return err
	}
	query := s.insertOnConflictUpdate(
		`agent_mcp_policies (agent_id,engine,mcp_name,state,created_at,updated_at)`,
		`(?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`agent_id,engine,mcp_name`,
		`state=VALUES(state),updated_at=CURRENT_TIMESTAMP`,
		`state=excluded.state,updated_at=CURRENT_TIMESTAMP`,
	)
	_, err = s.db.ExecContext(ctx, query, agentID, engine, name, normalized)
	return err
}
