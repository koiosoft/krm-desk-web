import { router } from '@inertiajs/react';
import { Check, ChevronsUpDown, Loader2 } from 'lucide-react';
import { useState } from 'react';

import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar';
import { Button } from '@/components/ui/button';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { computeContrastForeground, getTenantInitials, normalizeHexColor } from '@/lib/brand';
import type { TenantSummary } from '@/types';

interface TenantSwitcherProps {
    activeTenant: TenantSummary | null | undefined;
    tenants: TenantSummary[];
}

export function TenantSwitcher({ activeTenant, tenants }: TenantSwitcherProps) {
    const [switchingUuid, setSwitchingUuid] = useState<string | null>(null);
    const activeTenants = tenants.filter((tenant) => tenant.is_active !== false);
    const isSwitching = switchingUuid !== null;

    function handleSwitch(tenant: TenantSummary) {
        if (isSwitching || tenant.uuid === activeTenant?.uuid) {
            return;
        }

        router.post(
            '/tenant/switch',
            { tenant_uuid: tenant.uuid },
            {
                preserveScroll: true,
                onStart: () => setSwitchingUuid(tenant.uuid),
                onFinish: () => setSwitchingUuid(null),
            },
        );
    }

    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={isSwitching || activeTenants.length === 0}
                    aria-label="Switch workspace"
                    className="max-w-56 justify-between gap-2 hover:bg-muted hover:text-foreground"
                >
                    <span className="flex min-w-0 items-center gap-2">
                        <span
                            className="size-2 shrink-0 rounded-full bg-primary ring-1 ring-border"
                            aria-hidden="true"
                        />
                        <span className="truncate">{activeTenant?.name ?? 'Select workspace'}</span>
                    </span>
                    {isSwitching ? (
                        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" aria-hidden="true" />
                    ) : (
                        <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                    )}
                </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-64">
                <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">Workspaces</DropdownMenuLabel>
                <DropdownMenuSeparator />
                {activeTenants.length === 0 ? (
                    <DropdownMenuItem disabled>No active workspaces</DropdownMenuItem>
                ) : (
                    activeTenants.map((tenant) => {
                        const isCurrent = tenant.uuid === activeTenant?.uuid;
                        const swatchColor = normalizeHexColor(tenant.brand_primary);

                        return (
                            <DropdownMenuItem
                                key={tenant.uuid}
                                disabled={isSwitching}
                                onSelect={() => handleSwitch(tenant)}
                                className="flex cursor-pointer items-center justify-between gap-2"
                            >
                                <span className="flex min-w-0 items-center gap-2.5">
                                    <Avatar key={tenant.uuid} size="sm">
                                        {tenant.logo_url ? (
                                            <AvatarImage src={tenant.logo_url} alt={tenant.name} />
                                        ) : null}
                                        <AvatarFallback
                                            className="text-[10px] font-semibold"
                                            style={
                                                swatchColor
                                                    ? {
                                                          backgroundColor: swatchColor,
                                                          color: computeContrastForeground(swatchColor),
                                                      }
                                                    : undefined
                                            }
                                        >
                                            {getTenantInitials(tenant.name)}
                                        </AvatarFallback>
                                    </Avatar>
                                    <span className="flex min-w-0 flex-col">
                                        <span className="truncate text-sm font-medium">{tenant.name}</span>
                                        <span className="truncate text-xs text-muted-foreground">{tenant.slug}</span>
                                    </span>
                                </span>
                                {isCurrent ? (
                                    <Check className="size-4 shrink-0 text-primary" aria-label="Active workspace" />
                                ) : null}
                            </DropdownMenuItem>
                        );
                    })
                )}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}
