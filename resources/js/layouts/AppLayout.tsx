import { Form, Head, Link, router, usePage } from '@inertiajs/react';
import type { ConnectionStatus } from 'laravel-echo';
import {
    Check,
    ChevronDown,
    Globe,
    Inbox,
    LayoutDashboard,
    LogOut,
    Menu,
    MessageSquare,
    type LucideIcon,
} from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';

import { TenantSwitcher } from '@/components/TenantSwitcher';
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
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet';
import {
    createTranslator,
    resolveLocale,
    SUPPORTED_LOCALES,
    updateUserLocale,
    type SupportedLocale,
    type TranslationKey,
} from '@/i18n';
import { buildBrandCssVariables, getTenantInitials } from '@/lib/brand';
import { updatePresenceAvailability } from '@/lib/presence';
import { cn } from '@/lib/utils';
import type { AgentAvailability, PageProps } from '@/types';

const ROOT_TOKEN_KEYS = ['--primary', '--primary-foreground', '--accent'] as const;
const AVAILABILITY_OPTIONS: readonly AgentAvailability[] = ['online', 'away', 'offline'];

interface NavItem {
    labelKey: TranslationKey;
    href: string;
    icon: LucideIcon;
}

const NAV_ITEMS: readonly NavItem[] = [
    { labelKey: 'nav.dashboard', href: '/dashboard', icon: LayoutDashboard },
    { labelKey: 'nav.inboxes', href: '/inboxes', icon: Inbox },
    { labelKey: 'nav.conversations', href: '/conversations', icon: MessageSquare },
];

function isNavItemActive(currentPath: string, href: string): boolean {
    return currentPath === href || currentPath.startsWith(`${href}/`);
}

function normalizeAvailability(value: string | null | undefined): AgentAvailability {
    if (value === 'online' || value === 'away' || value === 'offline') {
        return value;
    }

    return 'offline';
}

function availabilityDotClass(availability: AgentAvailability, connectionStatus?: ConnectionStatus): string {
    if (connectionStatus === 'connecting' || connectionStatus === 'reconnecting' || connectionStatus === 'failed') {
        return 'bg-warning-border';
    }

    if (connectionStatus === 'disconnected') {
        return 'bg-muted-foreground';
    }

    if (availability === 'online') {
        return 'bg-emerald-dot';
    }

    if (availability === 'away') {
        return 'bg-on-warning-container';
    }

    return 'bg-muted-foreground';
}

function availabilityLabelKey(availability: AgentAvailability): TranslationKey {
    if (availability === 'online') {
        return 'availability.online';
    }

    if (availability === 'away') {
        return 'availability.away';
    }

    return 'availability.offline';
}

function localeLabelKey(locale: SupportedLocale): TranslationKey {
    return locale === 'en' ? 'locale.en' : 'locale.es';
}

function NavLinks({
    currentPath,
    label,
    onNavigate,
    className,
}: {
    currentPath: string;
    label: (key: TranslationKey) => string;
    onNavigate?: () => void;
    className?: string;
}) {
    return (
        <>
            {NAV_ITEMS.map(({ labelKey, href, icon: Icon }) => {
                const active = isNavItemActive(currentPath, href);

                return (
                    <Link
                        key={href}
                        href={href}
                        aria-current={active ? 'page' : undefined}
                        onClick={onNavigate}
                        className={cn(
                            'inline-flex shrink-0 items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring',
                            active
                                ? 'bg-primary text-primary-foreground'
                                : 'text-on-surface-variant hover:bg-muted hover:text-foreground',
                            className,
                        )}
                    >
                        <Icon className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                        <span>{label(labelKey)}</span>
                    </Link>
                );
            })}
        </>
    );
}

export interface AppLayoutProps {
    title?: string;
    fullHeight?: boolean;
    availability?: string;
    connectionStatus?: ConnectionStatus;
    onAvailabilityChange?: (next: AgentAvailability) => void;
    children: ReactNode;
}

export function AppLayout({
    title,
    fullHeight = false,
    availability,
    connectionStatus,
    onAvailabilityChange,
    children,
}: AppLayoutProps) {
    const { url, props } = usePage<PageProps>();
    const { active_tenant: activeTenant, tenants = [], auth, name: appName, membership } = props;
    const resolvedLocale = resolveLocale(props.locale);
    const t = createTranslator(resolvedLocale);
    const rawSupportedLocales = Array.isArray(props.supported_locales) ? props.supported_locales : SUPPORTED_LOCALES;
    const supportedLocales = rawSupportedLocales
        .filter((code): code is SupportedLocale => (SUPPORTED_LOCALES as readonly string[]).includes(code))
        .filter((code, index, list) => list.indexOf(code) === index);
    const availableLocales: readonly SupportedLocale[] =
        supportedLocales.length > 0 ? supportedLocales : SUPPORTED_LOCALES;

    const membershipAvailability = normalizeAvailability(membership?.availability ?? 'offline');
    const [localAvailability, setLocalAvailability] = useState<AgentAvailability>(membershipAvailability);
    const [isUpdatingAvailability, setIsUpdatingAvailability] = useState(false);
    const [isUpdatingLocale, setIsUpdatingLocale] = useState(false);
    const [localeError, setLocaleError] = useState<string | null>(null);
    const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

    useEffect(() => {
        if (availability === undefined) {
            setLocalAvailability(membershipAvailability);
        }
    }, [availability, membershipAvailability]);

    const effectiveAvailability = normalizeAvailability(availability ?? localAvailability);
    const currentPath = url.split('?')[0];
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

    async function handleLocaleSelect(nextLocale: SupportedLocale) {
        if (isUpdatingLocale || nextLocale === resolvedLocale) {
            return;
        }

        setIsUpdatingLocale(true);
        setLocaleError(null);

        try {
            const confirmed = await updateUserLocale(nextLocale);
            if (confirmed) {
                router.reload({ only: ['locale'] });
            }
        } catch {
            setLocaleError(t('locale.error'));
        } finally {
            setIsUpdatingLocale(false);
        }
    }

    async function handleAvailabilitySelect(nextAvailability: AgentAvailability) {
        if (isUpdatingAvailability || nextAvailability === effectiveAvailability) {
            return;
        }

        setIsUpdatingAvailability(true);

        try {
            const response = await updatePresenceAvailability(nextAvailability);
            if (!response) {
                return;
            }

            if (onAvailabilityChange) {
                onAvailabilityChange(nextAvailability);
            } else {
                setLocalAvailability(normalizeAvailability(response.availability));
            }
        } finally {
            setIsUpdatingAvailability(false);
        }
    }

    return (
        <div
            style={brandStyle}
            className={cn(
                'bg-background text-foreground',
                fullHeight ? 'flex h-dvh flex-col overflow-hidden' : 'min-h-screen',
            )}
        >
            {title ? <Head title={title} /> : null}
            <header className="sticky top-0 z-40 h-[52px] shrink-0 border-b border-border bg-surface">
                <div className="flex h-full items-center justify-between gap-2 px-3 sm:px-4">
                    <div className="flex min-w-0 items-center gap-2 md:gap-4">
                        <Sheet open={mobileMenuOpen} onOpenChange={setMobileMenuOpen}>
                            <SheetTrigger asChild>
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-sm"
                                    aria-label={t('nav.openMenu')}
                                    className="md:hidden"
                                >
                                    <Menu className="size-4" strokeWidth={1.75} aria-hidden="true" />
                                </Button>
                            </SheetTrigger>
                            <SheetContent side="left" className="w-72 gap-4 p-4">
                                <SheetHeader className="p-0">
                                    <SheetTitle className="flex items-center gap-2 text-sm font-semibold">
                                        <span className="truncate">{tenantName}</span>
                                    </SheetTitle>
                                </SheetHeader>
                                <nav aria-label={t('nav.primary')} className="flex flex-col gap-1">
                                    <NavLinks
                                        currentPath={currentPath}
                                        label={t}
                                        onNavigate={() => setMobileMenuOpen(false)}
                                        className="w-full justify-start"
                                    />
                                </nav>
                                <div className="border-t border-border pt-4">
                                    <TenantSwitcher activeTenant={activeTenant} tenants={tenants} />
                                </div>
                            </SheetContent>
                        </Sheet>

                        <Link
                            href="/dashboard"
                            className="flex min-w-0 items-center gap-2 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        >
                            <Avatar key={activeTenant?.uuid ?? 'default-tenant'} size="sm">
                                {tenantLogoUrl ? <AvatarImage src={tenantLogoUrl} alt={tenantName} /> : null}
                                <AvatarFallback className="bg-primary text-[10px] font-semibold text-primary-foreground">
                                    {getTenantInitials(tenantName)}
                                </AvatarFallback>
                            </Avatar>
                            <span className="truncate text-sm font-semibold tracking-tight">{tenantName}</span>
                        </Link>

                        <nav aria-label={t('nav.primary')} className="hidden items-center gap-1 md:flex">
                            <NavLinks currentPath={currentPath} label={t} />
                        </nav>
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
                        <div className="hidden sm:block">
                            <TenantSwitcher activeTenant={activeTenant} tenants={tenants} />
                        </div>

                        <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                                <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    disabled={isUpdatingAvailability}
                                    aria-label={t('availability.label')}
                                    className="gap-1.5 px-2 hover:bg-muted hover:text-foreground sm:px-2.5"
                                >
                                    <span
                                        className={cn(
                                            'size-2 shrink-0 rounded-full',
                                            availabilityDotClass(effectiveAvailability, connectionStatus),
                                        )}
                                        aria-hidden="true"
                                    />
                                    <span className="hidden text-xs font-medium sm:inline">
                                        {t(availabilityLabelKey(effectiveAvailability))}
                                    </span>
                                    <ChevronDown
                                        className="size-4 shrink-0 text-muted-foreground"
                                        strokeWidth={1.75}
                                        aria-hidden="true"
                                    />
                                </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end" className="w-44">
                                <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">
                                    {t('availability.label')}
                                </DropdownMenuLabel>
                                <DropdownMenuSeparator />
                                {AVAILABILITY_OPTIONS.map((option) => (
                                    <DropdownMenuItem
                                        key={option}
                                        disabled={isUpdatingAvailability}
                                        onSelect={() => {
                                            void handleAvailabilitySelect(option);
                                        }}
                                        className="flex cursor-pointer items-center justify-between gap-2"
                                    >
                                        <span className="flex items-center gap-2">
                                            <span
                                                className={cn(
                                                    'size-2 shrink-0 rounded-full',
                                                    availabilityDotClass(option),
                                                )}
                                                aria-hidden="true"
                                            />
                                            <span>{t(availabilityLabelKey(option))}</span>
                                        </span>
                                        {effectiveAvailability === option ? (
                                            <Check className="size-4 shrink-0 text-primary" strokeWidth={1.75} />
                                        ) : null}
                                    </DropdownMenuItem>
                                ))}
                            </DropdownMenuContent>
                        </DropdownMenu>

                        <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                                <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    disabled={isUpdatingLocale}
                                    aria-label={t('locale.label')}
                                    className="gap-1.5 px-2 hover:bg-muted hover:text-foreground"
                                >
                                    <Globe className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                    <span className="hidden text-xs font-medium uppercase sm:inline">
                                        {resolvedLocale}
                                    </span>
                                </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end" className="w-40">
                                <DropdownMenuLabel className="text-xs font-medium text-muted-foreground">
                                    {t('locale.label')}
                                </DropdownMenuLabel>
                                <DropdownMenuSeparator />
                                {availableLocales.map((localeOption) => (
                                    <DropdownMenuItem
                                        key={localeOption}
                                        disabled={isUpdatingLocale}
                                        onSelect={() => {
                                            void handleLocaleSelect(localeOption);
                                        }}
                                        className="flex cursor-pointer items-center justify-between gap-2"
                                    >
                                        <span>{t(localeLabelKey(localeOption))}</span>
                                        {resolvedLocale === localeOption ? (
                                            <Check className="size-4 shrink-0 text-primary" strokeWidth={1.75} />
                                        ) : null}
                                    </DropdownMenuItem>
                                ))}
                            </DropdownMenuContent>
                        </DropdownMenu>

                        {user ? (
                            <span className="hidden max-w-36 truncate text-xs text-on-surface-variant lg:inline">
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
                                    aria-label={t('nav.logout')}
                                    className="gap-1.5 px-2 hover:bg-muted hover:text-foreground sm:px-2.5"
                                >
                                    <LogOut className="size-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                                    <span className="hidden sm:inline">{t('nav.logout')}</span>
                                </Button>
                            )}
                        </Form>
                    </div>
                </div>
            </header>

            {localeError ? (
                <div
                    role="alert"
                    className="shrink-0 border-b border-expired-border bg-expired-container px-4 py-1.5 text-xs font-medium text-on-expired-container"
                >
                    {localeError}
                </div>
            ) : null}

            <main
                className={cn(
                    fullHeight
                        ? 'flex min-h-0 flex-1 flex-col overflow-hidden'
                        : 'mx-auto w-full max-w-7xl px-4 py-6 sm:px-6 lg:px-8',
                )}
            >
                {children}
            </main>
        </div>
    );
}

export default AppLayout;
