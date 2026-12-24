export type AgentKind = 'human' | 'ai';

export interface Agent {
    uuid: string;
    kind: AgentKind;
    display_name: string;
    is_active: boolean;
}
