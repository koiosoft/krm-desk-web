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
    default_locale?: string;
}

export interface Membership {
    role: string;
    availability: string;
    last_active_at: string | null;
}

export interface PageProps {
    name?: string;
    auth?: {
        user?: AuthUser | null;
    } | null;
    active_tenant?: TenantSummary | null;
    tenants?: TenantSummary[];
    membership?: Membership | null;
    status?: string | null;
    locale?: string;
    supported_locales?: string[];
    [key: string]: unknown;
}
