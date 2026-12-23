export interface AuthUser {
    name: string;
    email: string;
}

export interface TenantSummary {
    uuid: string;
    name: string;
    slug: string;
    brand_primary: string;
    brand_accent: string;
    logo_url: string | null;
    is_active?: boolean;
}

export interface TenantMembership {
    role: string;
    availability: string;
    last_active_at: string | null;
}

export interface AppPageProps {
    name?: string;
    auth?: {
        user?: AuthUser | null;
    } | null;
    active_tenant?: TenantSummary | null;
    tenants?: TenantSummary[];
    membership?: TenantMembership | null;
    status?: string | null;
    [key: string]: unknown;
}
