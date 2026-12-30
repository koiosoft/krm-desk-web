package feature_test

import (
	"context"
	"encoding/json/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcasttest"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func assertNoHardeningLeaksInPayload(t *testing.T, body string, payload map[string]any, forbiddenSecrets ...string) {
	t.Helper()

	for _, secret := range forbiddenSecrets {
		if strings.Contains(body, secret) {
			t.Fatalf("Inertia payload leaked secret %q: %s", secret, body)
		}
	}

	forbiddenKeys := map[string]bool{
		"id":                    true,
		"tenant_id":             true,
		"inbox_id":              true,
		"contact_id":            true,
		"conversation_id":       true,
		"message_id":            true,
		"attachment_id":         true,
		"assigned_agent_id":     true,
		"sender_agent_id":       true,
		"agent_id":              true,
		"user_id":               true,
		"default_ai_agent_id":   true,
		"ai_provider_id":        true,
		"ai_profile_id":         true,
		"primary_model_id":      true,
		"decision_model_id":     true,
		"embedding_model_id":    true,
		"collection_id":         true,
		"item_id":               true,
		"chunk_id":              true,
		"encrypted_config":      true,
		"encrypted_api_key":     true,
		"api_key":               true,
		"extra_headers":         true,
		"webhook_secret":        true,
		"storage_path":          true,
		"embedding":             true,
		"embeddings":            true,
		"embedding_model":       true,
		"embedding_dimensions":  true,
		"tsv":                   true,
		"content_hash":          true,
		"knowledge_collections": true,
		"knowledge_items":       true,
		"knowledge_chunks":      true,
		"retrieved_chunks":      true,
		"system_prompt":         true,
		"guardrails":            true,
		"jev_rules":             true,
	}

	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch typed := v.(type) {
		case map[string]any:
			for k, child := range typed {
				if k == "retrieved_chunks" && strings.HasPrefix(path, "root.props.ai_turn_traces[") && strings.HasSuffix(path, "]") {
					walk(child, path+"."+k)
					continue
				}
				if forbiddenKeys[k] {
					t.Fatalf("forbidden internal/secret key %q exposed at %s", k, path)
				}
				walk(child, path+"."+k)
			}
		case []any:
			for idx, child := range typed {
				walk(child, path+"["+strconv.Itoa(idx)+"]")
			}
		}
	}
	walk(payload, "root")
}

// INT014: GET /inboxes and GET /conversations/{uuid} after migration 000160,
// including agent deletion nulling assignment/default_ai_agent_id and AI/system messages,
// asserting intact Inertia props, nullable relationships, and zero exposed BIGINT IDs or secrets.
func TestInertiaHardeningRegressionInboxesAndConversationDetail(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
	}))
	ctx := client.Context()

	now := time.Date(2026, time.December, 27, 14, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	user := seedDashboardUser(t, client, "Hardening Agent", "hardening-reg@example.test")
	otherUser := seedDashboardUser(t, client, "Other Tenant Agent", "hardening-other@example.test")

	tenant := seedDashboardTenant(t, ctx, "Hardening Tenant", "hardening-reg", "#0f172a", "#38bdf8", nil, true)
	otherTenant := seedDashboardTenant(t, ctx, "Other Hardening", "hardening-other", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "admin", "online", nil)

	var (
		deletedAIAgent models.Agent
		retainedAI     models.Agent
		waInbox        models.Inbox
		emailInbox     models.Inbox
		contact        models.Contact
		conv           models.Conversation
		inboundMsg     models.Message
		aiMsg          models.Message
		systemMsg      models.Message
		kCol           models.KnowledgeCollection
		kItem          models.KnowledgeItem
	)

	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		deletedAIAgent = models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Temporary AI",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &deletedAIAgent); err != nil {
			return err
		}

		retainedAI = models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Sofía",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &retainedAI); err != nil {
			return err
		}

		waInbox = models.Inbox{
			TenantID:         tenant.ID,
			UUID:             str.UUID7(),
			Name:             "WhatsApp Main",
			Channel:          inbox.ChannelWhatsApp,
			Category:         models.InboxCategoryGeneral,
			DefaultAIAgentID: &deletedAIAgent.ID,
		}
		if _, err := inbox.Create(txCtx, &waInbox, inbox.Config{
			"phone_number_id": "100200300400",
			"access_token":    "super-secret-wa-token",
			"app_secret":      "super-secret-app-secret",
			"verify_token":    "super-secret-verify-token",
		}); err != nil {
			return err
		}
		if err := model.Update(txCtx, &waInbox, db.Values{
			"default_ai_agent_id": deletedAIAgent.ID,
			"webhook_secret":      "super-secret-webhook",
		}); err != nil {
			return err
		}

		emailInbox = models.Inbox{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Support Email",
			Channel:  inbox.ChannelEmail,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &emailInbox, inbox.Config{
			"smtp_pass": "super-secret-smtp-pass",
		}); err != nil {
			return err
		}

		contact = models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Hardening Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv = models.Conversation{
			TenantID:        tenant.ID,
			UUID:            str.UUID7(),
			InboxID:         waInbox.ID,
			ContactID:       contact.ID,
			AssignedAgentID: &deletedAIAgent.ID,
			Status:          models.ConversationStatusOpen,
			InteractionType: models.ConversationInteractionTypeDirectMessage,
			AIPaused:        true,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}

		inboundMsg = models.Message{
			TenantID:       tenant.ID,
			UUID:           str.UUID7(),
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "Hello, I need help.",
			DeliveryStatus: models.MessageDeliveryStatusSent,
			CreatedAt:      now.Add(-3 * time.Minute),
			UpdatedAt:      now.Add(-3 * time.Minute),
		}
		if err := model.Create(txCtx, &inboundMsg); err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, `
			INSERT INTO attachments (
				tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path,
				original_filename, mime_type, size_bytes, status, created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, 'local', ?, 'receipt.png', 'image/png', 256, 'ready', NOW(), NOW())
		`, tenant.ID, conv.ID, inboundMsg.ID, "tenants/1/conversations/1/receipt.png"); err != nil {
			return err
		}

		aiMsg = models.Message{
			TenantID:       tenant.ID,
			UUID:           str.UUID7(),
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionOutbound,
			SenderType:     models.MessageSenderTypeAgent,
			SenderAgentID:  &retainedAI.ID,
			Body:           "Hi! I am Sofía.",
			DeliveryStatus: models.MessageDeliveryStatusSent,
			CreatedAt:      now.Add(-2 * time.Minute),
			UpdatedAt:      now.Add(-2 * time.Minute),
		}
		if err := model.Create(txCtx, &aiMsg); err != nil {
			return err
		}

		systemMsg = models.Message{
			TenantID:       tenant.ID,
			UUID:           str.UUID7(),
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInternalNote,
			SenderType:     models.MessageSenderTypeSystem,
			Body:           "AI paused and handed off to a human agent.",
			DeliveryStatus: models.MessageDeliveryStatusSent,
			CreatedAt:      now.Add(-1 * time.Minute),
			UpdatedAt:      now.Add(-1 * time.Minute),
		}
		if err := model.Create(txCtx, &systemMsg); err != nil {
			return err
		}

		// Seed AI provider keys, extra_headers, embedding model, knowledge collection/item/chunk, and turn log
		// so Inertia & Reverb responses are verified not to expose any AI/RAG internals.
		encAIKey, err := crypt.EncryptString(txCtx, "sk-or-v1-inertia-provider-secret")
		if err != nil {
			return err
		}
		aiProv := models.AIProvider{
			TenantID:        tenant.ID,
			Name:            "Hardening AI Provider",
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         "https://openrouter.ai/api/v1",
			EncryptedAPIKey: &encAIKey,
			ExtraHeaders:    db.NewJSON(map[string]string{"X-Secret-Provider-Header": "extra-header-secret-value"}),
			IsActive:        true,
		}
		if err := model.Create(txCtx, &aiProv); err != nil {
			return err
		}
		chatModel := models.AIModel{
			TenantID:     tenant.ID,
			AIProviderID: aiProv.ID,
			Name:         "Hardening Chat",
			ModelSlug:    "openai/gpt-4o-mini",
			ModelKind:    models.AIModelKindChat,
			CreditTier:   models.AIModelCreditTier1x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &chatModel); err != nil {
			return err
		}
		dims := models.KnowledgeChunkEmbeddingDimensions
		embedModel := models.AIModel{
			TenantID:            tenant.ID,
			AIProviderID:        aiProv.ID,
			Name:                "Hardening Embed",
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			CreditTier:          models.AIModelCreditTier1x,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embedModel); err != nil {
			return err
		}
		aiProfile := models.AIProfile{
			TenantID:       tenant.ID,
			Name:           "Hardening Profile",
			SystemPrompt:   "internal-system-prompt-secret",
			PrimaryModelID: chatModel.ID,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &aiProfile); err != nil {
			return err
		}
		if err := model.Create(txCtx, &models.AgentAIConfig{
			TenantID:    tenant.ID,
			AgentID:     retainedAI.ID,
			AIProfileID: aiProfile.ID,
		}); err != nil {
			return err
		}
		kCol = models.KnowledgeCollection{
			TenantID:         tenant.ID,
			Name:             "Hardening Knowledge",
			Slug:             "hardening-knowledge",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &embedModel.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &kCol); err != nil {
			return err
		}
		kItem = models.KnowledgeItem{
			TenantID:      tenant.ID,
			CollectionID:  kCol.ID,
			Slug:          "internal-fact",
			Title:         "Internal Fact",
			Content:       "super-secret-knowledge-snippet-body",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      10,
			ContentHash:   services.ComputeKnowledgeContentHash("Internal Fact", "super-secret-knowledge-snippet-body", models.KnowledgeItemInjectionModeOnDemand),
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &kItem); err != nil {
			return err
		}
		vec := make(db.Vector, models.KnowledgeChunkEmbeddingDimensions)
		vec[0] = 0.875
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       tenant.ID,
			ItemID:         kItem.ID,
			ChunkIndex:     0,
			Content:        kItem.Content,
			Embedding:      vec,
			EmbeddingModel: embedModel.ModelSlug,
		}); err != nil {
			return err
		}
		retMode := models.AITurnLogRetrievalModeHybrid
		turnLog := models.AITurnLog{
			TenantID:          tenant.ID,
			ConversationID:    conv.ID,
			TriggerMessageID:  &inboundMsg.ID,
			ResponseMessageID: &aiMsg.ID,
			AgentID:           &retainedAI.ID,
			AIProfileID:       &aiProfile.ID,
			PrimaryModelID:    &chatModel.ID,
			Outcome:           models.AITurnLogOutcomeSent,
			RetrievalMode:     &retMode,
			RetrievedChunks: db.NewJSON([]models.AITurnLogRetrievedChunk{{
				ItemUUID:       kItem.UUID,
				CollectionUUID: kCol.UUID,
				ChunkIndex:     0,
				Source:         "hybrid",
				Score:          0.032,
			}}),
		}
		if err := model.Create(txCtx, &turnLog); err != nil {
			return err
		}

		// Delete assigned/default AI agent -> composite FKs SET NULL both inboxes.default_ai_agent_id and conversations.assigned_agent_id.
		if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE tenant_id = ? AND id = ?", tenant.ID, deletedAIAgent.ID); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed hardening regression fixture: %v", err)
	}

	// Seed a second tenant inbox with secret to verify zero cross-tenant leakage.
	if err := (services.TenantContext{}).WithTenantTx(ctx, otherTenant.ID, otherUser.ID, func(txCtx context.Context) error {
		otherInb := models.Inbox{
			TenantID: otherTenant.ID,
			UUID:     str.UUID7(),
			Name:     "Other Tenant Inbox",
			Channel:  inbox.ChannelLivechat,
		}
		_, err := inbox.Create(txCtx, &otherInb, inbox.Config{"widget_secret": "other-tenant-secret"})
		return err
	}); err != nil {
		t.Fatalf("seed other tenant inbox: %v", err)
	}

	// Grant runtime DML privileges and switch to unprivileged role krm_app.
	grantConversationRuntimePrivileges(t, ctx)
	if _, err := db.Exec(ctx, "GRANT SELECT ON attachments TO krm_app"); err != nil {
		t.Fatalf("grant attachments select: %v", err)
	}

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	forbiddenSecrets := []string{
		"super-secret-wa-token",
		"super-secret-app-secret",
		"super-secret-verify-token",
		"super-secret-webhook",
		"super-secret-smtp-pass",
		"other-tenant-secret",
		"Other Tenant Inbox",
		"tenants/1/conversations/1/receipt.png",
		"sk-or-v1-inertia-provider-secret",
		"X-Secret-Provider-Header",
		"extra-header-secret-value",
		"internal-system-prompt-secret",
		"super-secret-knowledge-snippet-body",
		"0.875",
	}

	// 1. GET /inboxes
	inboxesRes := authed.Get("/inboxes").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Inboxes/Index")

	var inboxesRaw map[string]any
	if err := json.Unmarshal([]byte(inboxesRes.Body), &inboxesRaw); err != nil {
		t.Fatalf("unmarshal GET /inboxes payload: %v", err)
	}
	assertNoHardeningLeaksInPayload(t, inboxesRes.Body, inboxesRaw, forbiddenSecrets...)

	inboxesProps, ok := inboxesRaw["props"].(map[string]any)
	if !ok {
		t.Fatalf("missing props object in GET /inboxes")
	}
	if _, ok := inboxesProps["auth"].(map[string]any); !ok {
		t.Fatalf("missing props.auth in GET /inboxes")
	}
	if tenantProp, ok := inboxesProps["active_tenant"].(map[string]any); !ok || tenantProp["uuid"] != tenant.UUID {
		t.Fatalf("unexpected props.active_tenant in GET /inboxes: %#v", inboxesProps["active_tenant"])
	}
	if _, ok := inboxesProps["membership"].(map[string]any); !ok {
		t.Fatalf("missing props.membership in GET /inboxes")
	}
	if _, ok := inboxesProps["tenants"].([]any); !ok {
		t.Fatalf("missing props.tenants in GET /inboxes")
	}
	inboxItems, ok := inboxesProps["inboxes"].([]any)
	if !ok || len(inboxItems) != 2 {
		t.Fatalf("expected 2 inboxes in GET /inboxes, got %#v", inboxesProps["inboxes"])
	}
	seenInboxUUIDs := map[string]bool{}
	for _, raw := range inboxItems {
		item := raw.(map[string]any)
		seenInboxUUIDs[item["uuid"].(string)] = true
	}
	if !seenInboxUUIDs[waInbox.UUID] || !seenInboxUUIDs[emailInbox.UUID] {
		t.Fatalf("missing expected inbox UUIDs in GET /inboxes: %#v", seenInboxUUIDs)
	}

	// 2. GET /conversations/{uuid}
	convRes := authed.Get("/conversations/"+conv.UUID).
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Conversations/Index")

	var convRaw map[string]any
	if err := json.Unmarshal([]byte(convRes.Body), &convRaw); err != nil {
		t.Fatalf("unmarshal GET /conversations/{uuid} payload: %v", err)
	}
	assertNoHardeningLeaksInPayload(t, convRes.Body, convRaw, forbiddenSecrets...)

	convProps, ok := convRaw["props"].(map[string]any)
	if !ok {
		t.Fatalf("missing props object in GET /conversations/{uuid}")
	}
	if tenantProp, ok := convProps["active_tenant"].(map[string]any); !ok || tenantProp["uuid"] != tenant.UUID {
		t.Fatalf("unexpected props.active_tenant in GET /conversations/{uuid}: %#v", convProps["active_tenant"])
	}
	if _, ok := convProps["auth"].(map[string]any); !ok {
		t.Fatalf("missing props.auth in GET /conversations/{uuid}")
	}
	if _, ok := convProps["membership"].(map[string]any); !ok {
		t.Fatalf("missing props.membership in GET /conversations/{uuid}")
	}
	if _, ok := convProps["conversations"].(map[string]any); !ok {
		t.Fatalf("missing props.conversations in GET /conversations/{uuid}")
	}

	selected, ok := convProps["selected_conversation"].(map[string]any)
	if !ok {
		t.Fatalf("missing props.selected_conversation: %#v", convProps["selected_conversation"])
	}
	if selected["uuid"] != conv.UUID {
		t.Fatalf("selected_conversation.uuid = %v, want %q", selected["uuid"], conv.UUID)
	}
	// Agent deletion must leave assigned_agent cleanly serialized as null.
	if selected["assigned_agent"] != nil {
		t.Fatalf("expected selected_conversation.assigned_agent = null after agent deletion, got %#v", selected["assigned_agent"])
	}
	if selectedInbox, ok := selected["inbox"].(map[string]any); !ok || selectedInbox["uuid"] != waInbox.UUID {
		t.Fatalf("unexpected selected_conversation.inbox: %#v", selected["inbox"])
	}
	if selectedContact, ok := selected["contact"].(map[string]any); !ok || selectedContact["uuid"] != contact.UUID {
		t.Fatalf("unexpected selected_conversation.contact: %#v", selected["contact"])
	}

	msgs, ok := selected["messages"].([]any)
	if !ok || len(msgs) != 3 {
		t.Fatalf("expected 3 messages in selected_conversation, got %#v", selected["messages"])
	}

	m0 := msgs[0].(map[string]any)
	if m0["uuid"] != inboundMsg.UUID || m0["sender_type"] != models.MessageSenderTypeContact || m0["sender_agent"] != nil {
		t.Fatalf("unexpected inbound message prop: %#v", m0)
	}
	if atts, ok := m0["attachments"].([]any); !ok || len(atts) != 1 || atts[0].(map[string]any)["mime_type"] != "image/png" {
		t.Fatalf("unexpected inbound attachments prop: %#v", m0["attachments"])
	}

	m1 := msgs[1].(map[string]any)
	if m1["uuid"] != aiMsg.UUID || m1["sender_type"] != models.MessageSenderTypeAgent {
		t.Fatalf("unexpected AI message prop: %#v", m1)
	}
	aiSender, ok := m1["sender_agent"].(map[string]any)
	if !ok || aiSender["uuid"] != retainedAI.UUID || aiSender["kind"] != models.AgentKindAI || aiSender["display_name"] != "Sofía" {
		t.Fatalf("unexpected AI sender_agent prop: %#v", m1["sender_agent"])
	}

	m2 := msgs[2].(map[string]any)
	if m2["uuid"] != systemMsg.UUID || m2["direction"] != models.MessageDirectionInternalNote ||
		m2["sender_type"] != models.MessageSenderTypeSystem || m2["sender_agent"] != nil {
		t.Fatalf("unexpected system message prop: %#v", m2)
	}

	traces, ok := convProps["ai_turn_traces"].([]any)
	if !ok || len(traces) != 1 {
		t.Fatalf("expected 1 entry in props.ai_turn_traces, got %#v", convProps["ai_turn_traces"])
	}
	trace0 := traces[0].(map[string]any)
	if trace0["trigger_message_uuid"] != inboundMsg.UUID || trace0["response_message_uuid"] != aiMsg.UUID || trace0["agent_name"] != "Sofía" {
		t.Fatalf("unexpected ai_turn_traces[0] join fields: %#v", trace0)
	}
	traceChunks, ok := trace0["retrieved_chunks"].([]any)
	if !ok || len(traceChunks) != 1 {
		t.Fatalf("expected 1 projected retrieved_chunks entry, got %#v", trace0["retrieved_chunks"])
	}
	chunk0 := traceChunks[0].(map[string]any)
	if len(chunk0) != 6 || chunk0["item_uuid"] != kItem.UUID || chunk0["item_title"] != kItem.Title || chunk0["collection_uuid"] != kCol.UUID || chunk0["source"] != "hybrid" {
		t.Fatalf("unexpected projected retrieved_chunks[0]: %#v", chunk0)
	}

	// 3. GET /conversations index list also exposes zero internal IDs, embeddings, provider keys, or extra headers,
	// and omits ai_turn_traces entirely.
	convIndexRes := authed.Get("/conversations").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Conversations/Index")
	var convIndexRaw map[string]any
	if err := json.Unmarshal([]byte(convIndexRes.Body), &convIndexRaw); err != nil {
		t.Fatalf("unmarshal GET /conversations payload: %v", err)
	}
	assertNoHardeningLeaksInPayload(t, convIndexRes.Body, convIndexRaw, forbiddenSecrets...)
	if convIndexProps, ok := convIndexRaw["props"].(map[string]any); ok {
		if _, exists := convIndexProps["ai_turn_traces"]; exists {
			t.Fatalf("GET /conversations must omit ai_turn_traces key, got %#v", convIndexProps["ai_turn_traces"])
		}
	}

	// 4. Reverb broadcast payloads for inbox and conversation updates also expose zero internal IDs, embeddings, provider keys, or extra headers.
	broadcasts := broadcasttest.New(client)
	if err := ws.PublishInboxUpdated(ctx, ws.NewInboxUpdated(tenant.UUID, waInbox, "updated", now)); err != nil {
		t.Fatalf("PublishInboxUpdated: %v", err)
	}
	if err := ws.PublishInternalNote(ctx, ws.NewInternalNote(tenant.UUID, conv.UUID, waInbox.UUID, systemMsg, nil)); err != nil {
		t.Fatalf("PublishInternalNote: %v", err)
	}
	for _, b := range broadcasts.Broadcasts() {
		raw := string(b.Data)
		assertNoHardeningLeaksInPayload(t, raw, b.Payload(), forbiddenSecrets...)
	}
}
