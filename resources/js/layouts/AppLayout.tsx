import { Form, Head, Link, usePage } from '@inertiajs/react';
import { LogOut } from 'lucide-react';
import { useEffect, type ReactNode } from 'react';

import { TenantSwitcher } from '@/components/TenantSwitcher';
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar';
import { Button } from '@/components/ui/button';
import { buildBrandCssVariables, getTenantInitials } from '@/lib/brand';
import type { PageProps } from '@/types';

const ROOT_TOKEN_KEYS = ['--primary', '--primary-foreground', '--accent'] as const;
interface AppLayoutProps {
    title?: string;
    children: ReactNode;
}

export function AppLayout({ title, children }: AppLayoutProps) {
    const { active_tenant: activeTenant, tenants = [], auth, name: appName } = usePage<PageProps>().props;
    const brandStyle = buildBrandCssVariables(activeTenant);
    const tenantName = activeTenant?.name ?? appName ?? 'KRM Desk';
    const tenantLogoUrl = activeTenant?.logo_url ?? null;
    const user = auth?.user ?? null;

    useEffect(() => {
        const tokens = buildBrandCssVariables(activeTenant);

        for (const key of ROOT_TOKEN_KEYS) {
            document.documentElement.style.setProperty(key, tokens[key]);
        }

        return () => {
            for (const key of ROOT_TOKEN_KEYS) {
                document.documentElement.style.removeProperty(key);
            }
        };
    }, [activeTenant]);
    return (
        <div style={brandStyle} className="min-h-screen bg-background text-foreground">
            {title ? <Head title={title} /> : null}
            <div className="h-1 w-full bg-primary" aria-hidden="true" />
            <header className="sticky top-0 z-40 border-b border-border bg-card/95 backdrop-blur supports-[backdrop-filter]:bg-card/80">
                <div className="mx-auto flex h-14 max-w-7xl items-center justify-between gap-4 px-4 sm:px-6 lg:px-8">
                    <Link
                        href="/dashboard"
                        className="flex min-w-0 items-center gap-3 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                        <Avatar key={activeTenant?.uuid ?? 'default-tenant'} size="default">
                            {tenantLogoUrl ? <AvatarImage src={tenantLogoUrl} alt={tenantName} /> : null}
                            <AvatarFallback className="bg-primary text-xs font-semibold text-primary-foreground">
                                {getTenantInitials(tenantName)}
                            </AvatarFallback>
                        </Avatar>
                        <div className="flex min-w-0 items-center gap-2">
                            <span className="truncate text-sm font-semibold tracking-tight">{tenantName}</span>
                            <span
                                className="hidden size-2 shrink-0 rounded-full bg-accent sm:inline-block"
                                aria-hidden="true"
                            />
                        </div>
                    </Link>

                    <div className="flex items-center gap-2 sm:gap-3">
                        <TenantSwitcher activeTenant={activeTenant} tenants={tenants} />

                        {user ? (
                            <span className="hidden max-w-44 truncate text-xs text-muted-foreground md:inline">
                                {user.name}
                            </span>
                        ) : null}

                        <Form action="/logout" method="post">
                            {({ processing }) => (
                                <Button
                                    type="submit"
                                    variant="outline"
                                    size="sm"
                                    disabled={processing}
                                    className="gap-1.5 hover:bg-muted hover:text-foreground"
                                >
                                    <LogOut className="size-3.5" aria-hidden="true" />
                                    <span>{processing ? 'Signing out...' : 'Log out'}</span>
                                </Button>
                            )}
                        </Form>
                    </div>
                </div>
            </header>

            <main className="mx-auto w-full max-w-7xl px-4 py-6 sm:px-6 lg:px-8">{children}</main>
        </div>
    );
}

export default AppLayout;
