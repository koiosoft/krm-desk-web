export type AgentKind = 'human' | 'ai';

export type AgentAvailability = 'online' | 'away' | 'offline';

export interface Agent {
    uuid: string;
    kind: AgentKind;
    display_name: string;
    is_active: boolean;
}

export interface AvailabilityUpdatedEvent {
    tenant_uuid: string;
    agent_uuid?: string | null;
    agent_kind?: AgentKind;
    availability: string;
    last_active_at?: string | null;
    updated_at: string;
}
