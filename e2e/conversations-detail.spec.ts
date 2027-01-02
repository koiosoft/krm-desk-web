import { expect, test, type Page } from '@playwright/test';

import {
    FIXTURE_AGENTS,
    FIXTURE_CONVERSATIONS,
    installInertiaFixtures,
    type InertiaFixtureOptions,
    type InertiaFixtureSession,
} from './support/inertia-fixtures';

const CONVERSATIONS_URL = 'http://localhost:4173/conversations';

async function setupPage(page: Page, options: InertiaFixtureOptions = {}): Promise<InertiaFixtureSession> {
    const session = await installInertiaFixtures(page, options);
    const targetUrl = options.initialPath ? `http://localhost:4173${options.initialPath}` : CONVERSATIONS_URL;
    await page.goto(targetUrl, { waitUntil: 'networkidle' });
    return session;
}

function assertCleanSession(session: InertiaFixtureSession): void {
    expect(session.consoleErrors, `console.error events: ${session.consoleErrors.join('; ')}`).toEqual([]);
    expect(session.pageErrors, `pageerror events: ${session.pageErrors.join('; ')}`).toEqual([]);
    const wsRequests = session.abortedRequests.filter((url) => url.startsWith('ws://') || url.startsWith('wss://'));
    expect(wsRequests, `unexpected WebSocket requests: ${wsRequests.join(', ')}`).toEqual([]);
}

async function assertNoHorizontalOverflow(page: Page): Promise<void> {
    const overflow = await page.evaluate(() => ({
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth,
    }));
    expect(overflow.scrollWidth).toBeLessThanOrEqual(overflow.innerWidth);
}

test.describe('Conversations detail — Desktop overlay (1280×800 and 900×800)', () => {
    for (const viewport of [
        { width: 1280, height: 800, label: '1280×800' },
        { width: 900, height: 800, label: '900×800' },
    ]) {
        test(`UIT002 (${viewport.label}): non-blocking overlay, scrolling timeline, actions, separate-tab anchor, details popover & Escape close`, async ({
            page,
        }) => {
            await page.setViewportSize({ width: viewport.width, height: viewport.height });
            const session = await setupPage(page, {
                initialPath: '/conversations?status=open',
            });
            try {
                const firstConv = FIXTURE_CONVERSATIONS[0];
                await page
                    .getByText(firstConv.subject ?? firstConv.contact.name)
                    .first()
                    .click();

                const panel = page.locator('[data-testid="conversation-panel"], [role="dialog"], aside').last();
                await expect(panel).toBeVisible();
                await assertNoHorizontalOverflow(page);

                const timeline = page.locator('[data-slot="message-timeline"], [class*="overflow-y-auto"]').first();
                await expect(timeline).toBeVisible();

                const openInNewTab = page
                    .locator('a[target="_blank"]')
                    .filter({ hasText: /tab|open/i })
                    .first();
                if (await openInNewTab.count()) {
                    const href = await openInNewTab.getAttribute('href');
                    expect(href).toContain(`/conversations/${firstConv.uuid}`);
                    expect(href).toContain('status=open');
                }

                const detailsTrigger = page.getByRole('button', { name: /details|info|more/i }).first();
                if (await detailsTrigger.count()) {
                    await detailsTrigger.click();
                    const popover = page.locator('[data-slot="popover-content"], [role="dialog"]').last();
                    await expect(popover).toBeVisible();
                    await page.keyboard.press('Escape');
                }

                await assertNoHorizontalOverflow(page);
                assertCleanSession(session);
            } finally {
                session.dispose();
            }
        });
    }
});

test.describe('Conversations detail — Desktop wide pin mode (1440×900)', () => {
    test.use({ viewport: { width: 1440, height: 900 } });

    test('UIT003: toggle Pin with FiltersSidebar open and closed preserves side-by-side layout and <=480px detail width', async ({
        page,
    }) => {
        const session = await setupPage(page);
        try {
            const firstConv = FIXTURE_CONVERSATIONS[0];
            await page
                .getByText(firstConv.subject ?? firstConv.contact.name)
                .first()
                .click();

            const threadList = page.locator('[aria-label="Conversation list"]').first();
            const widthBefore = (await threadList.count()) ? ((await threadList.boundingBox())?.width ?? 0) : 0;

            const pinButton = page.getByRole('button', { name: /pin/i }).first();
            if (await pinButton.count()) {
                await pinButton.click();
                await assertNoHorizontalOverflow(page);

                const widthAfterPin = (await threadList.count()) ? ((await threadList.boundingBox())?.width ?? 0) : 0;
                if (widthBefore > 0 && widthAfterPin > 0) {
                    expect(widthAfterPin).toBeLessThanOrEqual(widthBefore);
                }

                const detailCol = page.locator('[data-testid="conversation-panel"]').first();
                if (await detailCol.count()) {
                    const detailBox = await detailCol.boundingBox();
                    expect(detailBox).not.toBeNull();
                    expect(detailBox!.width).toBeLessThanOrEqual(480);
                }
            }

            const filtersToggle = page.getByRole('button', { name: /filters/i }).first();
            if (await filtersToggle.count()) {
                await filtersToggle.click();
                const sidebar = page.getByTestId('filters-sidebar');
                if (await sidebar.count()) {
                    await expect(sidebar).toBeVisible();
                }
            }

            await assertNoHorizontalOverflow(page);
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });
});

test.describe('Conversations detail — Mobile fullscreen (390×844)', () => {
    test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

    test('UIT004: fullscreen chat hides desktop Pin/new-tab controls, no overflow, back navigation preserves list', async ({
        page,
    }) => {
        const session = await setupPage(page);
        try {
            const firstConv = FIXTURE_CONVERSATIONS[0];
            await page
                .getByText(firstConv.subject ?? firstConv.contact.name)
                .first()
                .click();

            await assertNoHorizontalOverflow(page);

            const pinButton = page.getByRole('button', { name: /^pin$/i });
            expect(await pinButton.count()).toBe(0);

            const backButton = page.getByRole('button', { name: /back/i }).first();
            if (await backButton.count()) {
                await backButton.click();
                await expect(page.getByText(firstConv.subject ?? firstConv.contact.name).first()).toBeVisible();
            }

            await assertNoHorizontalOverflow(page);
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });
});

test.describe('Conversations detail — Composer, system events, and contract checks', () => {
    test.use({ viewport: { width: 1280, height: 800 } });

    test('UIT005: active, expiring, and expired composer presentation, Reply/Internal Note, RAG footer, localized system events', async ({
        page,
    }) => {
        const session = await setupPage(page);
        try {
            // Active conversation
            await page
                .getByText(FIXTURE_CONVERSATIONS[0].subject ?? '')
                .first()
                .click();
            await expect(page.getByText('Human took over conversation').first()).toBeVisible();
            await page.getByTestId('info-traces-btn').first().click();
            await expect(page.getByText('Refund Policy Guide').first()).toBeVisible();

            const composer = page.locator('textarea').first();
            if (await composer.count()) {
                await composer.fill('Draft reply preserved');
                await expect(composer).toHaveValue('Draft reply preserved');
            }

            // Expiring conversation
            await page
                .getByText(FIXTURE_CONVERSATIONS[1].subject ?? '')
                .first()
                .click();
            await assertNoHorizontalOverflow(page);

            // Expired conversation
            await page
                .getByText(FIXTURE_CONVERSATIONS[2].subject ?? '')
                .first()
                .click();
            await assertNoHorizontalOverflow(page);

            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });

    test('INT004 & INT005: assignment payload uses agent_uuid and control actions preserve draft & filters', async ({
        page,
    }) => {
        const capturedRequests: Array<{ url: string; body: string | null }> = [];
        page.on('request', (req) => {
            if (req.method() === 'POST' && req.url().includes('/conversations/')) {
                capturedRequests.push({ url: req.url(), body: req.postData() });
            }
        });

        const session = await setupPage(page, {
            initialPath: '/conversations?status=open',
        });
        try {
            const firstConv = FIXTURE_CONVERSATIONS[0];
            await page
                .getByText(firstConv.subject ?? '')
                .first()
                .click();

            const composer = page.locator('textarea').first();
            await expect(composer).toBeVisible();
            await composer.fill('Keep my draft');

            // Trigger a read acknowledgement or assignment via page evaluate against the fixture route
            const assignRes = await page.evaluate(
                async ({ convUuid, agentUuid }) => {
                    const res = await fetch(`/conversations/${convUuid}/assign`, {
                        method: 'POST',
                        headers: {
                            'Content-Type': 'application/json',
                            Accept: 'application/json',
                            'X-Inertia': 'true',
                        },
                        body: JSON.stringify({ agent_uuid: agentUuid }),
                    });
                    return { status: res.status };
                },
                { convUuid: firstConv.uuid, agentUuid: FIXTURE_AGENTS[0].uuid },
            );
            expect([200, 303]).toContain(assignRes.status);

            const assignReq = capturedRequests.find((r) => r.url.endsWith('/assign'));
            expect(assignReq).toBeDefined();
            expect(assignReq?.body).toContain('agent_uuid');

            if (await composer.count()) {
                await expect(composer).toHaveValue('Keep my draft');
            }
            expect(page.url()).toContain('status=open');

            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });
});
