import { Form, Head, usePage } from '@inertiajs/react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import type { PageProps } from '@/types/tenant';

function getErrorMessage(errors: Record<string, unknown> | undefined, field: string): string | undefined {
    const value = errors?.[field];
    return typeof value === 'string' && value.length > 0 ? value : undefined;
}

function getOtherErrorMessage(errors: Record<string, unknown> | undefined): string | undefined {
    if (!errors) {
        return undefined;
    }

    for (const [key, value] of Object.entries(errors)) {
        if (key !== 'email' && key !== 'password' && typeof value === 'string' && value.length > 0) {
            return value;
        }
    }

    return undefined;
}

export default function Login() {
    const page = usePage<PageProps>();
    const pageErrors = page.props.errors;
    const status = typeof page.props.status === 'string' && page.props.status.length > 0 ? page.props.status : null;
    const appName = typeof page.props.name === 'string' && page.props.name.length > 0 ? page.props.name : 'KRM Desk';

    return (
        <div className="flex min-h-screen flex-col items-center justify-center bg-background px-4 py-12 text-foreground sm:px-6">
            <Head title="Sign in" />
            <main className="w-full max-w-sm rounded-xl border border-border bg-card p-6 text-card-foreground shadow-sm sm:p-8">
                <header className="mb-6 flex flex-col gap-1.5">
                    <p className="text-xs font-medium tracking-wide text-muted-foreground uppercase">{appName}</p>
                    <h1 className="text-xl font-semibold tracking-tight">Sign in</h1>
                    <p className="text-sm text-muted-foreground">
                        Enter your credentials to continue to your workspace.
                    </p>
                </header>

                {status ? (
                    <div
                        role="status"
                        className="mb-4 rounded-md border border-border bg-muted px-3 py-2 text-sm text-foreground"
                    >
                        {status}
                    </div>
                ) : null}

                <Form action="/login" method="post" className="flex flex-col gap-4">
                    {({ errors, processing }) => {
                        const emailError = getErrorMessage(errors, 'email') ?? getErrorMessage(pageErrors, 'email');
                        const passwordError =
                            getErrorMessage(errors, 'password') ?? getErrorMessage(pageErrors, 'password');
                        const formError = getOtherErrorMessage(errors) ?? getOtherErrorMessage(pageErrors);

                        return (
                            <>
                                {formError ? (
                                    <div
                                        role="alert"
                                        className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive"
                                    >
                                        {formError}
                                    </div>
                                ) : null}

                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="email">Email</Label>
                                    <Input
                                        id="email"
                                        name="email"
                                        type="email"
                                        autoComplete="email"
                                        autoFocus
                                        required
                                        aria-invalid={Boolean(emailError)}
                                        aria-describedby={emailError ? 'email-error' : undefined}
                                        placeholder="you@company.com"
                                    />
                                    {emailError ? (
                                        <p id="email-error" role="alert" className="text-sm text-destructive">
                                            {emailError}
                                        </p>
                                    ) : null}
                                </div>

                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="password">Password</Label>
                                    <Input
                                        id="password"
                                        name="password"
                                        type="password"
                                        autoComplete="current-password"
                                        required
                                        aria-invalid={Boolean(passwordError)}
                                        aria-describedby={passwordError ? 'password-error' : undefined}
                                    />
                                    {passwordError ? (
                                        <p id="password-error" role="alert" className="text-sm text-destructive">
                                            {passwordError}
                                        </p>
                                    ) : null}
                                </div>

                                <div className="flex items-center gap-2">
                                    <input
                                        id="remember"
                                        name="remember"
                                        type="checkbox"
                                        value="true"
                                        className="size-4 rounded border-input accent-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                    />
                                    <Label htmlFor="remember" className="font-normal text-muted-foreground">
                                        Remember me
                                    </Label>
                                </div>

                                <Button type="submit" disabled={processing} className="mt-2 w-full">
                                    {processing ? 'Signing in...' : 'Sign in'}
                                </Button>
                            </>
                        );
                    }}
                </Form>
            </main>
        </div>
    );
}
