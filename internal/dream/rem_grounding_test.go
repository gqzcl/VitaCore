package dream

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func makeUserTurn(session, scope, channel, text string) sqlcgen.ConversationTurn {
	return sqlcgen.ConversationTurn{
		TurnID:          uuid.New(),
		TenantID:        "test",
		SessionID:       session,
		SessionKind:     "interactive",
		ScopeDomain:     scope,
		Channel:         channel,
		Role:            "user",
		CleanContent:    text,
		SourceTrustTier: sqlcgen.SourceTrustTierEnumUserExplicit,
	}
}

func makeAssistantTurn(session, scope, channel, text string) sqlcgen.ConversationTurn {
	return sqlcgen.ConversationTurn{
		TurnID:          uuid.New(),
		TenantID:        "test",
		SessionID:       session,
		SessionKind:     "interactive",
		ScopeDomain:     scope,
		Channel:         channel,
		Role:            "assistant",
		CleanContent:    text,
		SourceTrustTier: sqlcgen.SourceTrustTierEnumAssistantDerived,
	}
}

func makeExplicitEpisode(session, scope, theme, summary string, turnIDs ...uuid.UUID) sqlcgen.MemoryEpisode {
	return sqlcgen.MemoryEpisode{
		EpisodeID:         uuid.New(),
		TenantID:          "test",
		ScopeDomain:       scope,
		ThematicScope:     theme,
		SummaryText:       summary,
		SourceSessionID:   session,
		SourceTurnIds:     turnIDs,
		SourceTrustTier:   sqlcgen.SourceTrustTierEnumAssistantDerived,
		TrustState:        sqlcgen.TrustStateEnumVerified,
		LifecycleState:    sqlcgen.LifecycleStateEnumActive,
		DisclosureChannel: sqlcgen.DisclosureChannelEnumExplicit,
		MentionPolicy:     sqlcgen.MentionPolicyEnumProactiveOk,
		RecallCount:       3,
		UniqueQueryCount:  2,
	}
}

func TestREMParaphrasedSummaryGroundsToOriginalUserSentences(t *testing.T) {
	t.Run("chinese paraphrase extracts grounded user sentence and skips chitchat or one-off command", func(t *testing.T) {
		const wantSentence = "以后写 PG 迁移时，必须先用 EXPLAIN 检查索引再提交。"
		userTurn := makeUserTurn("s-zh-1", "work", "proxy", "早安！帮我把 README 里的错别字改一下。"+wantSentence)
		assistantTurn := makeAssistantTurn("s-zh-1", "work", "proxy", "好的，我来修改错别字，也记下你的 PG 迁移规范。")
		const summary = "用户强调编写 PG 迁移时要先使用 EXPLAIN 检查索引后再提交。"
		ep := makeExplicitEpisode("s-zh-1", "work", "conversation", summary, userTurn.TurnID, assistantTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{
				userTurn.TurnID:      userTurn,
				assistantTurn.TurnID: assistantTurn,
			},
			episodes: []sqlcgen.MemoryEpisode{ep},
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected 1 grounded group and 0 dropped, got len=%d dropped=%d (%+v)", len(groups), dropped, groups)
		}
		for _, items := range groups {
			if len(items) != 1 {
				t.Fatalf("expected 1 verified user sentence, got %+v", items)
			}
			got := items[0].quoteRef
			if got.TurnID != userTurn.TurnID || got.Text != wantSentence {
				t.Fatalf("quote = %+v, want turn=%s text=%q", got, userTurn.TurnID, wantSentence)
			}
			if got.Text == summary {
				t.Fatal("paraphrased LLM summary must never be emitted as a quote")
			}
			if len(verifiedQuotes([]quoteRef{got}, data.byTurn)) != 1 {
				t.Fatalf("quote %+v failed verbatim verifiedQuotes check", got)
			}
		}
	})

	t.Run("english paraphrase with inflections grounds to original user sentence", func(t *testing.T) {
		const wantSentence = "Always validate a durable transaction before acknowledgement."
		userTurn := makeUserTurn("s-en-1", "work", "proxy", "Thanks! Please fix this typo for now. "+wantSentence)
		const summary = "The user insists on validating durable transactions prior to acknowledgement."
		ep := makeExplicitEpisode("s-en-1", "work", "commit", summary, userTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{userTurn.TurnID: userTurn},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected 1 grounded group, got len=%d dropped=%d", len(groups), dropped)
		}
		items := groups[topicKey{scope: "work", theme: "commit"}]
		if len(items) != 1 || items[0].Text != wantSentence || items[0].TurnID != userTurn.TurnID {
			t.Fatalf("unexpected grounded observations: %+v", items)
		}
	})

	t.Run("long user sentence with compound chinese nouns grounds condensed summary", func(t *testing.T) {
		const wantSentence = "在日常维护后端服务时，每次上线前必须先检查超时配置并在测试库验证写入性能。"
		userTurn := makeUserTurn("s-zh-long", "work", "proxy", wantSentence)
		const summary = "用户坚持后端服务上线前必须先检查超时配置并验证写入性能。"
		ep := makeExplicitEpisode("s-zh-long", "work", "deploy", summary, userTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{userTurn.TurnID: userTurn},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected condensed summary to ground to user sentence, got len=%d dropped=%d", len(groups), dropped)
		}
		items := groups[topicKey{scope: "work", theme: "deploy"}]
		if len(items) != 1 || items[0].Text != wantSentence {
			t.Fatalf("unexpected grounded sentence: %+v", items)
		}
	})

	t.Run("mixed affirmative-negative user rule allows condensed affirmative summary", func(t *testing.T) {
		const wantSentence = "每次发布前必须先核对数据库回滚脚本，不要直接上线。"
		userTurn := makeUserTurn("s-mixed-pol", "work", "proxy", wantSentence)
		const summary = "用户要求每次发布前必须核对数据库回滚脚本。"
		ep := makeExplicitEpisode("s-mixed-pol", "work", "release", summary, userTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{userTurn.TurnID: userTurn},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected mixed-polarity condensation to pass, got len=%d dropped=%d", len(groups), dropped)
		}
	})

	t.Run("multi-turn paraphrased summary grounds each supported user sentence", func(t *testing.T) {
		const s1 = "所有数据库迁移脚本必须保持幂等。"
		const s2 = "核心查询上线前必须检查执行计划。"
		u1 := makeUserTurn("s-multi", "work", "proxy", s1)
		u2 := makeUserTurn("s-multi", "work", "proxy", s2)
		const summary = "用户要求数据库迁移脚本保持幂等，并且核心查询上线前需检查执行计划。"
		ep := makeExplicitEpisode("s-multi", "work", "migrations", summary, u1.TurnID, u2.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{
				u1.TurnID: u1,
				u2.TurnID: u2,
			},
			episodes: []sqlcgen.MemoryEpisode{ep},
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected 1 group with 2 grounded quotes, got len=%d dropped=%d", len(groups), dropped)
		}
		items := groups[topicKey{scope: "work", theme: "migrations"}]
		if len(items) != 2 || items[0].Text != s1 || items[1].Text != s2 {
			t.Fatalf("unexpected multi-turn grounded quotes: %+v", items)
		}
	})
}

func TestREMRejectsUngroundedAndAssistantOnlySummaries(t *testing.T) {
	t.Run("fabricated summary is dropped instead of becoming a quote", func(t *testing.T) {
		userTurn := makeUserTurn("s-fab", "work", "proxy", "我在配置数据库超时参数时，总是先在测试环境压测。")
		ep := makeExplicitEpisode("s-fab", "work", "database", "用户建议数据库统一改用 MySQL 替代 PostgreSQL。", userTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{userTurn.TurnID: userTurn},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
			t.Fatalf("fabricated summary was not dropped: groups=%+v dropped=%d", groups, dropped)
		}
	})

	t.Run("summary grounded only in assistant reply is rejected", func(t *testing.T) {
		userTurn := makeUserTurn("s-asst-only", "work", "proxy", "我们最近在排查 Redis 缓存问题。")
		assistantTurn := makeAssistantTurn("s-asst-only", "work", "proxy", "建议始终给 Redis 缓存加上随机过期时间并配置熔断降级。")
		ep := makeExplicitEpisode("s-asst-only", "work", "redis", "关于 Redis 缓存，建议始终给它加上随机过期时间并配置熔断降级。", userTurn.TurnID, assistantTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{
				userTurn.TurnID:      userTurn,
				assistantTurn.TurnID: assistantTurn,
			},
			episodes: []sqlcgen.MemoryEpisode{ep},
		}
		if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
			t.Fatalf("assistant-only summary must be dropped: groups=%+v dropped=%d", groups, dropped)
		}
	})

	t.Run("assistant turn verbatim match is rejected", func(t *testing.T) {
		const ruleText = "Always run schema lint before pushing database migrations."
		assistantTurn := makeAssistantTurn("s-asst-verb", "work", "proxy", ruleText)
		ep := makeExplicitEpisode("s-asst-verb", "work", "migrations", ruleText, assistantTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{assistantTurn.TurnID: assistantTurn},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
			t.Fatalf("assistant verbatim turn must be dropped: groups=%+v dropped=%d", groups, dropped)
		}
	})

	t.Run("polarity inversion summary is rejected", func(t *testing.T) {
		userTurn := makeUserTurn("s-pol", "work", "proxy", "不要在生产环境直接修改数据库表结构。")
		ep := makeExplicitEpisode("s-pol", "work", "ddl", "总是直接在生产环境修改数据库表结构。", userTurn.TurnID)

		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{userTurn.TurnID: userTurn},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
			t.Fatalf("polarity-inverted summary must be dropped: groups=%+v dropped=%d", groups, dropped)
		}
	})

	t.Run("episode without source_turn_ids cannot use unverified summary as quote", func(t *testing.T) {
		ep := makeExplicitEpisode("s-noturn", "work", "ops", "Always run schema lint before pushing database migrations.")
		data := stageData{
			tenant:         "test",
			noninteractive: map[string]bool{},
			forgotten:      map[string]bool{},
			byTurn:         map[uuid.UUID]sqlcgen.ConversationTurn{},
			episodes:       []sqlcgen.MemoryEpisode{ep},
		}
		if groups, dropped := data.observations(); len(groups) != 0 || dropped != 1 {
			t.Fatalf("episode without source_turn_ids must be dropped: groups=%+v dropped=%d", groups, dropped)
		}
	})
}

func TestREMEpisodeIsolationPrivacyAndLineageGates(t *testing.T) {
	const quote = "Always validate a durable transaction before acknowledgement."
	cases := []struct {
		name  string
		build func() stageData
	}{
		{
			name: "cross scope source turn",
			build: func() stageData {
				turn := makeUserTurn("s1", "personal_life", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "cross session source turn",
			build: func() stageData {
				turn := makeUserTurn("s-other", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "subconscious disclosure channel",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				ep.DisclosureChannel = sqlcgen.DisclosureChannelEnumSubconscious
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "implicit_only mention policy",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				ep.MentionPolicy = sqlcgen.MentionPolicyEnumImplicitOnly
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "explicit_ask_only mention policy",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				ep.MentionPolicy = sqlcgen.MentionPolicyEnumExplicitAskOnly
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "candidate trust state",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				ep.TrustState = sqlcgen.TrustStateEnumCandidate
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "quarantined trust state",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				ep.TrustState = sqlcgen.TrustStateEnumQuarantined
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "forgotten lifecycle state",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				ep.LifecycleState = sqlcgen.LifecycleStateEnumForgotten
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "forgotten session",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				return stageData{
					tenant: "test", forgotten: map[string]bool{"s1": true},
					byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep},
				}
			},
		},
		{
			name: "erased source turn",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				turn.ErasedAt = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "noninteractive cron source turn",
			build: func() stageData {
				turn := makeUserTurn("s1", "work", "proxy", quote)
				turn.SessionKind = "cron"
				ep := makeExplicitEpisode("s1", "work", "commit", quote, turn.TurnID)
				return stageData{tenant: "test", byTurn: map[uuid.UUID]sqlcgen.ConversationTurn{turn.TurnID: turn}, episodes: []sqlcgen.MemoryEpisode{ep}}
			},
		},
		{
			name: "mixed tainted lineage with system_runtime",
			build: func() stageData {
				good := makeUserTurn("s1", "work", "proxy", quote)
				sys := makeUserTurn("s1", "work", "proxy", "system runtime note")
				sys.SourceTrustTier = sqlcgen.SourceTrustTierEnumSystemRuntime
				ep := makeExplicitEpisode("s1", "work", "commit", quote, good.TurnID, sys.TurnID)
				return stageData{
					tenant:   "test",
					byTurn:   map[uuid.UUID]sqlcgen.ConversationTurn{good.TurnID: good, sys.TurnID: sys},
					episodes: []sqlcgen.MemoryEpisode{ep},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.build()
			if groups, dropped := d.observations(); len(groups) != 0 || dropped != 1 {
				t.Fatalf("gate %q allowed observation: groups=%+v dropped=%d", tc.name, groups, dropped)
			}
		})
	}
}

func TestREMRejectsAssistantChitchatAndEphemeralUpgrades(t *testing.T) {
	engine := NewEngine(nil, config.Config{})

	blocked := []struct {
		name string
		role string
		text string
	}{
		{"assistant rule reply", "assistant", "Always run full database backups before schema changes."},
		{"chitchat chinese", "user", "哈哈，不要客气，谢谢你，辛苦了！"},
		{"chitchat english", "user", "Thanks, sounds good, have a nice day!"},
		{"question english with should", "user", "Should we restart the database right now?"},
		{"question chinese", "user", "PG 迁移有什么注意事项吗？"},
		{"ephemeral chinese with 不要", "user", "这次先不要跑全量测试，帮我只跑单测。"},
		{"ephemeral chinese task", "user", "帮我把 README 里的错别字改一下。"},
		{"ephemeral english with use", "user", "Use this temporary patch right now to unblock CI."},
		{"ephemeral english for now", "user", "Please fix this typo in rem.go for now."},
	}

	for _, tc := range blocked {
		t.Run(tc.name, func(t *testing.T) {
			byTurn := make(map[uuid.UUID]sqlcgen.ConversationTurn)
			var turns []sqlcgen.ConversationTurn
			var eps []sqlcgen.MemoryEpisode
			var directItems []observation
			for _, sess := range []string{"sess-1", "sess-2", "sess-3"} {
				turn := makeUserTurn(sess, "work", "proxy", tc.text)
				turn.Role = tc.role
				byTurn[turn.TurnID] = turn
				turns = append(turns, turn)
				ep := makeExplicitEpisode(sess, "work", "ops", tc.text, turn.TurnID)
				eps = append(eps, ep)
				directItems = append(directItems, observation{quoteRef: quoteRef{TurnID: turn.TurnID, Text: tc.text}, episode: &ep})
			}
			data := stageData{
				tenant:         "test",
				noninteractive: map[string]bool{},
				forgotten:      map[string]bool{},
				turns:          turns,
				byTurn:         byTurn,
				episodes:       eps,
			}
			if groups, _ := data.observations(); len(groups) != 0 {
				t.Fatalf("blocked input %q produced observations: %+v", tc.text, groups)
			}
			if prop, ok := engine.stageRule(data, topicKey{scope: "work", theme: "ops"}, tc.text, directItems, nil); ok {
				t.Fatalf("blocked input %q was upgraded to experience rule: %+v", tc.text, prop)
			}
		})
	}

	// Persistent rules and graveyard lessons remain eligible.
	for _, valid := range []string{
		"请记住：以后所有写库接口都必须使用幂等键。",
		"放弃方案：临时补丁；失败原因：重复写入；改用方案：持久化幂等键。",
		"Always use Atlas and Beacon to keep the lock around the write.",
	} {
		if isChitchatOrEphemeral(valid) {
			t.Fatalf("valid persistent lesson was wrongly filtered: %q", valid)
		}
	}
}

func TestREMLegacyStandaloneVsUnsettledCodexTurns(t *testing.T) {
	const lesson = "Always run unit tests before merging database migrations."
	legacyUser := makeUserTurn("legacy-s1", "work", "proxy", "早安！\n"+lesson+"\n帮我把 main.go 改一下。")
	legacyAssistant := makeAssistantTurn("legacy-s1", "work", "proxy", "Always run unit tests before merging database migrations.")
	codexByChannelAndSession := makeUserTurn("codex:thread-1:turn-1", "personal_life", "codex", lesson)
	codexBySessionOnly := makeUserTurn("codex:thread-2:turn-1", "personal_life", "cli", lesson)
	codexByChannelOnly := makeUserTurn("plain-session-3", "personal_life", "codex", lesson)

	// A Codex turn that only landed as a subconscious/implicit episode must also
	// be blocked from falling through to standalone turns.
	codexSubconsciousTurn := makeUserTurn("codex:thread-4:turn-1", "personal_life", "codex", lesson)
	codexSubconsciousEp := makeExplicitEpisode("codex:thread-4:turn-1", "personal_life", "conversation", lesson, codexSubconsciousTurn.TurnID)
	codexSubconsciousEp.DisclosureChannel = sqlcgen.DisclosureChannelEnumSubconscious
	codexSubconsciousEp.MentionPolicy = sqlcgen.MentionPolicyEnumImplicitOnly

	allTurns := []sqlcgen.ConversationTurn{
		legacyUser, legacyAssistant,
		codexByChannelAndSession, codexBySessionOnly, codexByChannelOnly,
		codexSubconsciousTurn,
	}
	byTurn := make(map[uuid.UUID]sqlcgen.ConversationTurn, len(allTurns))
	for _, turn := range allTurns {
		byTurn[turn.TurnID] = turn
	}

	data := stageData{
		tenant:         "test",
		noninteractive: map[string]bool{},
		forgotten:      map[string]bool{},
		turns:          allTurns,
		byTurn:         byTurn,
		episodes:       []sqlcgen.MemoryEpisode{codexSubconsciousEp},
	}

	groups, dropped := data.observations()
	if dropped != 1 {
		t.Fatalf("expected 1 dropped subconscious episode, got %d", dropped)
	}
	if len(groups) != 1 {
		t.Fatalf("expected only legacy standalone user turn to produce observations, got %+v", groups)
	}
	for key, items := range groups {
		if key.scope != "work" || len(items) != 1 || items[0].TurnID != legacyUser.TurnID || items[0].Text != lesson {
			t.Fatalf("unexpected observation key=%+v items=%+v", key, items)
		}
	}
}

func TestREMCodexSessionFoldingPreservesRawLineage(t *testing.T) {
	t.Run("logicalSessionID folding rules", func(t *testing.T) {
		threadA := "0195a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
		threadB := "0195a1b2-c3d4-7e5f-8a9b-999999999999"
		gotCount := countDistinctSessions([]string{
			"codex:" + threadA + ":0195a1b2-c3d4-7e5f-8a9b-111111111111",
			"codex:" + threadA + ":0195a1b2-c3d4-7e5f-8a9b-222222222222",
			"codex:" + threadA + ":0195a1b2-c3d4-7e5f-8a9b-333333333333",
			"codex:" + threadA,
		})
		if gotCount != 1 {
			t.Fatalf("same codex thread counted as %d distinct sessions, want 1", gotCount)
		}
		gotThree := countDistinctSessions([]string{
			"codex:" + threadA + ":t1",
			"codex:" + threadB + ":t1",
			"proxy-session-1",
		})
		if gotThree != 3 {
			t.Fatalf("three independent sessions counted as %d, want 3", gotThree)
		}
		if got := logicalSessionID("claude:s1:t1"); got != "claude:s1:t1" {
			t.Fatalf("non-codex session was unexpectedly modified: %q", got)
		}
	})

	const userSentence = "以后写 PG 迁移时，必须先用 EXPLAIN 检查索引再提交。"
	summaries := []string{
		"用户强调编写 PG 迁移时必须先跑 EXPLAIN 检查索引后再提交。",
		"用户在讨论 PG 迁移规范，要求提交前先用 EXPLAIN 检查索引。",
		"写 PG 迁移前需要先通过 EXPLAIN 检查索引再提交代码。",
	}
	engine := NewEngine(nil, config.Config{})

	t.Run("three turns in one codex thread count as one session and do not promote", func(t *testing.T) {
		thread := "0195c000-0000-7000-8000-000000000001"
		rawSessions := []string{
			"codex:" + thread + ":0195c000-0000-7000-8000-111111111111",
			"codex:" + thread + ":0195c000-0000-7000-8000-222222222222",
			"codex:" + thread + ":0195c000-0000-7000-8000-333333333333",
		}
		byTurn := make(map[uuid.UUID]sqlcgen.ConversationTurn)
		var turns []sqlcgen.ConversationTurn
		var eps []sqlcgen.MemoryEpisode
		for i, sess := range rawSessions {
			u := makeUserTurn(sess, "personal_life", "codex", userSentence)
			a := makeAssistantTurn(sess, "personal_life", "codex", "收到，已了解你的迁移流程。")
			byTurn[u.TurnID], byTurn[a.TurnID] = u, a
			turns = append(turns, u, a)
			eps = append(eps, makeExplicitEpisode(sess, "personal_life", "pg_migration", summaries[i], u.TurnID, a.TurnID))
		}
		data := stageData{
			tenant: "test", noninteractive: map[string]bool{}, forgotten: map[string]bool{},
			turns: turns, byTurn: byTurn, episodes: eps,
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected 1 grounded group from settled codex episodes, got len=%d dropped=%d", len(groups), dropped)
		}
		key := topicKey{scope: "personal_life", theme: "pg migration"}
		items := groups[key]
		if len(items) != 3 {
			t.Fatalf("expected 3 grounded observations, got %d", len(items))
		}
		ev, rawLineage := collectEvidence(key.scope, items, data.byTurn)
		if !slices.Equal(rawLineage, rawSessions) {
			t.Fatalf("raw lineage altered: got %v, want %v", rawLineage, rawSessions)
		}
		// Model observation patterns must also collapse the same Codex thread.
		if patterns := observeModelPatterns(key.scope, ev.Quotes, data.byTurn); len(patterns) != 0 {
			t.Fatalf("same codex thread produced false cross-session pattern: %+v", patterns)
		}
		// Unblessed rule must be blocked because recurrence == 1 < 3.
		if prop, ok := engine.stageRule(data, key, userSentence, items, nil); ok {
			t.Fatalf("same codex thread 3x repetition wrongly promoted rule: %+v", prop)
		}
		// Even when a persisted human blessing waives recurrence, recurrence_sessions
		// must record 1 while evidence_session_ids keeps all 3 raw session IDs.
		blessedID := uuid.New()
		rules := map[ruleKey]sqlcgen.ListExistingRulesForDreamRow{
			{scope: key.scope, kind: "rule", title: key.theme, guidance: userSentence}: {
				RuleID: blessedID, ScopeDomain: key.scope, RuleKind: "rule", Title: key.theme,
				GuidanceBody: userSentence, IsUserBlessed: true, TrustState: sqlcgen.TrustStateEnumCandidate,
			},
		}
		prop, ok := engine.stageRule(data, key, userSentence, items, rules)
		if !ok {
			t.Fatal("expected blessed candidate rule to pass gate")
		}
		if prop.phase != "rem" || prop.action != "create_l3_rule" || prop.risk != "high_review" {
			t.Fatalf("unexpected proposal metadata: %+v", prop)
		}
		change := prop.after.(ruleChange)
		if change.Recurrence != 1 {
			t.Fatalf("blessed same-thread recurrence = %d, want 1", change.Recurrence)
		}
		if !slices.Equal(change.Sessions, rawSessions) {
			t.Fatalf("raw session lineage = %v, want %v", change.Sessions, rawSessions)
		}
	})

	t.Run("three distinct codex threads with paraphrased summaries promote high_review rule preserving raw lineage", func(t *testing.T) {
		rawSessions := []string{
			"codex:0195d000-0000-7000-8000-000000000001:0195d000-0000-7000-8000-aaaaaaaaaaa1",
			"codex:0195d000-0000-7000-8000-000000000002:0195d000-0000-7000-8000-aaaaaaaaaaa2",
			"codex:0195d000-0000-7000-8000-000000000003:0195d000-0000-7000-8000-aaaaaaaaaaa3",
		}
		byTurn := make(map[uuid.UUID]sqlcgen.ConversationTurn)
		var turns []sqlcgen.ConversationTurn
		var eps []sqlcgen.MemoryEpisode
		for i, sess := range rawSessions {
			u := makeUserTurn(sess, "personal_life", "codex", userSentence)
			a := makeAssistantTurn(sess, "personal_life", "codex", "好的，我记住了。")
			byTurn[u.TurnID], byTurn[a.TurnID] = u, a
			turns = append(turns, u, a)
			eps = append(eps, makeExplicitEpisode(sess, "personal_life", "pg_migration", summaries[i], u.TurnID, a.TurnID))
		}
		data := stageData{
			tenant: "test", noninteractive: map[string]bool{}, forgotten: map[string]bool{},
			turns: turns, byTurn: byTurn, episodes: eps,
		}
		groups, dropped := data.observations()
		if dropped != 0 || len(groups) != 1 {
			t.Fatalf("expected 1 grounded group, got len=%d dropped=%d", len(groups), dropped)
		}
		key := topicKey{scope: "personal_life", theme: "pg migration"}
		items := groups[key]
		prop, ok := engine.stageRule(data, key, userSentence, items, nil)
		if !ok {
			t.Fatal("expected 3 independent codex threads with verified user quotes to pass promotion gate")
		}
		if prop.phase != "rem" || prop.action != "create_l3_rule" || prop.risk != "high_review" {
			t.Fatalf("unexpected proposal classification: %+v", prop)
		}
		change := prop.after.(ruleChange)
		if change.Guidance != userSentence {
			t.Fatalf("rule guidance = %q, want verbatim user sentence %q", change.Guidance, userSentence)
		}
		if change.Recurrence != 3 {
			t.Fatalf("distinct recurrence = %d, want 3", change.Recurrence)
		}
		if !slices.Equal(change.Sessions, rawSessions) {
			t.Fatalf("raw lineage sessions = %v, want %v", change.Sessions, rawSessions)
		}
		if len(change.Turns) != 6 {
			t.Fatalf("expected all 6 source_turn_ids preserved in lineage, got %d", len(change.Turns))
		}
		if len(change.Evidence.Quotes) != 3 {
			t.Fatalf("expected 3 verbatim user quotes, got %d", len(change.Evidence.Quotes))
		}
		for _, q := range change.Evidence.Quotes {
			turn := byTurn[q.TurnID]
			if turn.Role != "user" || q.Text != userSentence || !strings.Contains(turn.CleanContent, q.Text) {
				t.Fatalf("invalid evidence quote %+v for turn role=%q", q, turn.Role)
			}
		}
		if change.ActionBoundary["scope_domain"] != "personal_life" ||
			change.ActionBoundary["execution"] != "requires_explicit_authorization" {
			t.Fatalf("unexpected action boundary: %+v", change.ActionBoundary)
		}
		patterns := observeModelPatterns(key.scope, change.Evidence.Quotes, data.byTurn)
		if len(patterns) != 1 || len(patterns[0].EvidenceIDs) != 3 {
			t.Fatalf("expected 1 cross-session observation with 3 independent codex threads, got %+v", patterns)
		}
	})
}
