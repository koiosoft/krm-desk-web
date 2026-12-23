import { Link } from '@inertiajs/react';
import { Building2, RefreshCw, ShieldCheck } from 'lucide-react';

import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
    Card,
    CardAction,
    CardContent,
    CardDescription,
    CardFooter,
    CardHeader,
    CardTitle,
} from '@/components/ui/card';
import AppLayout from '@/layouts/AppLayout';
import { getTenantInitials } from '@/lib/brand';
import { cn } from '@/lib/utils';
import type { PageProps } from '@/types/tenant';

function getAvailabilityIndicatorClass(availability: string): string {
    switch (availability.toLowerCase()) {
        case 'online':
            return 'bg-primary';
        case 'away':
        case 'busy':
            return 'bg-accent';
        default:
            return 'bg-muted-foreground';
    }
}

export default function Dashboard({ auth, active_tenant: activeTenant, tenants = [], membership, status }: PageProps) {
    const user = auth?.user ?? null;
    const greetingName = user?.name?.trim() || 'there';
    const tenantName = activeTenant?.name ?? 'No active workspace';
    const tenantInitials = getTenantInitials(activeTenant?.name);
    const activeWorkspaceCount = tenants.length;

    return (
        <AppLayout title={activeTenant ? `Dashboard · ${activeTenant.name}` : 'Dashboard'}>
            <div className="flex flex-col gap-6">
                <section className="flex flex-col justify-between gap-4 sm:flex-row sm:items-end">
                    <div className="flex flex-col gap-1">
                        <p className="text-xs font-medium tracking-wide text-muted-foreground uppercase">Workspace</p>
                        <h1 className="text-2xl font-semibold tracking-tight text-foreground">
                            Welcome back, {greetingName}
                        </h1>
                        <p className="text-sm text-muted-foreground">
                            {user?.email
                                ? `Signed in as ${user.email} in ${tenantName}.`
                                : `Viewing workspace overview for ${tenantName}.`}
                        </p>
                    </div>

                    <div className="flex items-center gap-2">
                        <Button
                            asChild
                            variant="outline"
                            size="sm"
                            className="gap-1.5 hover:bg-muted hover:text-foreground"
                        >
                            <Link href="/dashboard">
                                <RefreshCw className="size-3.5" aria-hidden="true" />
                                <span>Refresh</span>
                            </Link>
                        </Button>
                    </div>
                </section>

                {typeof status === 'string' && status.length > 0 ? (
                    <div
                        role="status"
                        className="rounded-lg border border-border bg-muted px-4 py-3 text-sm text-foreground"
                    >
                        {status}
                    </div>
                ) : null}

                <div className="grid gap-6 lg:grid-cols-3">
                    <Card className="lg:col-span-2">
                        <CardHeader className="border-b border-border">
                            <div className="flex items-center gap-4">
                                <Avatar
                                    key={activeTenant?.uuid ?? 'no-tenant'}
                                    className="size-16 rounded-xl border border-border"
                                >
                                    {activeTenant?.logo_url ? (
                                        <AvatarImage
                                            src={activeTenant.logo_url}
                                            alt={`${tenantName} logo`}
                                            className="object-cover"
                                        />
                                    ) : null}
                                    <AvatarFallback className="rounded-xl bg-primary text-lg font-semibold text-primary-foreground">
                                        {tenantInitials}
                                    </AvatarFallback>
                                </Avatar>

                                <div className="flex min-w-0 flex-col gap-1">
                                    <CardTitle className="flex items-center gap-2 truncate text-lg">
                                        <Building2 className="size-4 shrink-0 text-primary" aria-hidden="true" />
                                        <span className="truncate">{tenantName}</span>
                                    </CardTitle>
                                    <CardDescription className="truncate font-mono text-xs">
                                        {activeTenant ? `/${activeTenant.slug}` : 'No tenant selected'}
                                    </CardDescription>
                                </div>
                            </div>

                            {activeTenant ? (
                                <CardAction>
                                    <Badge variant="secondary">Active tenant</Badge>
                                </CardAction>
                            ) : null}
                        </CardHeader>

                        <CardContent>
                            {activeTenant ? (
                                <dl className="grid gap-4 sm:grid-cols-2">
                                    <div className="flex flex-col gap-1 rounded-lg border border-border bg-muted/40 p-3">
                                        <dt className="text-xs font-medium text-muted-foreground">Tenant name</dt>
                                        <dd className="text-sm font-medium text-foreground">{activeTenant.name}</dd>
                                    </div>

                                    <div className="flex flex-col gap-1 rounded-lg border border-border bg-muted/40 p-3">
                                        <dt className="text-xs font-medium text-muted-foreground">Slug</dt>
                                        <dd className="font-mono text-sm text-foreground">{activeTenant.slug}</dd>
                                    </div>

                                    <div className="flex flex-col gap-1 rounded-lg border border-border bg-muted/40 p-3 sm:col-span-2">
                                        <dt className="text-xs font-medium text-muted-foreground">Tenant UUID</dt>
                                        <dd className="font-mono text-xs break-all text-foreground">
                                            {activeTenant.uuid}
                                        </dd>
                                    </div>

                                    <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/40 p-3 sm:col-span-2">
                                        <dt className="text-xs font-medium text-muted-foreground">
                                            Workspace branding preview
                                        </dt>
                                        <dd className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
                                            <span className="inline-flex items-center gap-2 rounded-md border border-border bg-background px-2.5 py-1 text-foreground">
                                                <span
                                                    className="size-3 rounded-full bg-primary ring-1 ring-border"
                                                    aria-hidden="true"
                                                />
                                                <span>Primary token</span>
                                            </span>
                                            <span className="inline-flex items-center gap-2 rounded-md border border-border bg-background px-2.5 py-1 text-foreground">
                                                <span
                                                    className="size-3 rounded-full bg-accent ring-1 ring-border"
                                                    aria-hidden="true"
                                                />
                                                <span>Accent token</span>
                                            </span>
                                            <span>
                                                {activeTenant.logo_url ? 'Custom logo active' : 'Using brand initials'}
                                            </span>
                                        </dd>
                                    </div>
                                </dl>
                            ) : (
                                <p className="text-sm text-muted-foreground">
                                    No active tenant branding is currently loaded for this session.
                                </p>
                            )}
                        </CardContent>

                        <CardFooter className="justify-between gap-4 border-t border-border text-xs text-muted-foreground">
                            <span>
                                {activeWorkspaceCount === 1
                                    ? '1 active workspace available'
                                    : `${activeWorkspaceCount} active workspaces available`}
                            </span>
                            <Link
                                href="/dashboard"
                                className="font-medium text-foreground underline-offset-4 hover:underline"
                            >
                                Workspace overview
                            </Link>
                        </CardFooter>
                    </Card>

                    <Card>
                        <CardHeader className="border-b border-border">
                            <CardTitle className="flex items-center gap-2 text-base">
                                <ShieldCheck className="size-4 text-primary" aria-hidden="true" />
                                <span>Membership</span>
                            </CardTitle>
                            <CardDescription>Your role and availability in {tenantName}.</CardDescription>
                        </CardHeader>

                        <CardContent className="flex flex-col gap-4">
                            {membership ? (
                                <>
                                    <div className="flex items-center justify-between gap-3 rounded-lg border border-border bg-muted/40 p-3">
                                        <span className="text-xs font-medium text-muted-foreground">Role</span>
                                        <Badge variant="default" className="capitalize">
                                            {membership.role}
                                        </Badge>
                                    </div>

                                    <div className="flex items-center justify-between gap-3 rounded-lg border border-border bg-muted/40 p-3">
                                        <span className="text-xs font-medium text-muted-foreground">Availability</span>
                                        <Badge variant="outline" className="gap-1.5 capitalize">
                                            <span
                                                className={cn(
                                                    'size-2 rounded-full',
                                                    getAvailabilityIndicatorClass(membership.availability),
                                                )}
                                                aria-hidden="true"
                                            />
                                            <span>{membership.availability}</span>
                                        </Badge>
                                    </div>
                                </>
                            ) : (
                                <p className="text-sm text-muted-foreground">Membership details unavailable.</p>
                            )}

                            {user ? (
                                <div className="flex flex-col gap-1 rounded-lg border border-border bg-muted/40 p-3">
                                    <span className="text-xs font-medium text-muted-foreground">Account</span>
                                    <span className="truncate text-sm font-medium text-foreground">{user.name}</span>
                                    <span className="truncate text-xs text-muted-foreground">{user.email}</span>
                                </div>
                            ) : null}
                        </CardContent>
                    </Card>
                </div>
            </div>
        </AppLayout>
    );
}
