package service

import (
	"errors"
	"strings"
	"testing"

	"atolla/server/internal/store"
)

func TestNormalizeLegacySectionsDefault(t *testing.T) {
	got := normalizeLegacySections(nil)
	if len(got) != len(store.AllLegacyMemorySections()) {
		t.Fatalf("empty input should default all sections, got %d", len(got))
	}
	got2 := normalizeLegacySections([]string{"profile", "bogus", "profile", "skills"})
	if len(got2) != 2 || got2[0] != "profile" || got2[1] != "skills" {
		t.Fatalf("unexpected %#v", got2)
	}
}

func TestFormatLegacyMountBlock(t *testing.T) {
	m := &store.LegacyMemory{AgentName: "林晓晴", JobTitle: "产品经理", BodyMarkdown: "## 基本档案\n- ok"}
	out := formatLegacyMountBlock(m)
	if !strings.Contains(out, "继承记忆 · 林晓晴") || !strings.Contains(out, "## 基本档案") {
		t.Fatalf("bad block: %s", out)
	}
}

func TestLegacySectionCatalogComplete(t *testing.T) {
	cat := LegacyMemorySectionCatalog()
	if len(cat) != 9 {
		t.Fatalf("want 9 sections, got %d", len(cat))
	}
}

func TestLegacyMemoryGenerationFailureStaysFailed(t *testing.T) {
	mem := &store.LegacyMemory{
		AgentName:     "测试员工",
		JobTitle:      "后端工程师",
		Engine:        "codex",
		Sections:      []string{store.LegacySecProfile, store.LegacySecProjects},
		MaterialsJSON: `{"recent_chat":"用户: 请设计迁移方案\n助手: 可以采用双写。"}`,
	}
	body, status, message := legacyMemoryGenerationOutcome(mem, "", errors.New("signal: killed"))
	if status != "failed" {
		t.Fatalf("generation error must stay failed, got %q", status)
	}
	if !strings.Contains(message, "signal: killed") {
		t.Fatalf("missing original generation error: %q", message)
	}
	if !strings.Contains(body, "生成失败") || !strings.Contains(body, "请设计迁移方案") {
		t.Fatalf("failed body should expose factual source snapshot, got: %s", body)
	}
}

func TestLegacyMemoryPromptForbidsTreatingDiscussionAsCompletedWork(t *testing.T) {
	mem := &store.LegacyMemory{
		AgentName: "测试员工",
		JobTitle:  "产品经理",
		Engine:    "claude",
		Sections:  []string{store.LegacySecProjects, store.LegacySecOpenItems},
	}
	mats := legacyMaterials{RecentChat: "用户: 请设计导出功能\n助手: 建议增加导出按钮。"}
	systemPrompt, userPrompt := buildLegacyMemoryPrompts(mem, mats)
	for _, required := range []string{"禁止补全、推测", "讨论、建议、计划不代表已经完成", "素材不足，待接手人补充"} {
		if !strings.Contains(systemPrompt, required) {
			t.Fatalf("system prompt missing grounding rule %q: %s", required, systemPrompt)
		}
	}
	if !strings.Contains(userPrompt, mats.RecentChat) {
		t.Fatalf("user prompt should contain captured chat materials")
	}
}

func TestValidateLegacyMemoryBodyRequiresSelectedSections(t *testing.T) {
	mem := &store.LegacyMemory{
		AgentName: "测试员工",
		JobTitle:  "后端工程师",
		Sections:  []string{store.LegacySecProfile, store.LegacySecSkills},
	}
	missingSkills := "# 离职记忆 · 测试员工（后端工程师）\n\n## 基本档案\n\n- 素材不足"
	if err := validateLegacyMemoryBody(mem, missingSkills); err == nil {
		t.Fatal("missing selected section should fail validation")
	}
	complete := missingSkills + "\n\n## 技能摘要\n\n- 素材不足，待接手人补充"
	if err := validateLegacyMemoryBody(mem, complete); err != nil {
		t.Fatalf("complete selected sections should pass: %v", err)
	}
}
