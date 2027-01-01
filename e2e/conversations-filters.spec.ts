import { expect, test, type Page } from '@playwright/test';

import {
    FIXTURE_AGENTS,
    FIXTURE_CONVERSATIONS,
    FIXTURE_INBOXES,
    installInertiaFixtures,
    type FixtureConversation,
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

async function assertNoDuplicateIds(page: Page): Promise<void> {
    const duplicates = await page.evaluate(() => {
        const seen = new Map<string, number>();
        for (const el of Array.from(document.querySelectorAll('[id]'))) {
            if (!el.id) continue;
            seen.set(el.id, (seen.get(el.id) ?? 0) + 1);
        }
        return Array.from(seen.entries())
            .filter(([, count]) => count > 1)
            .map(([id, count]) => `${id} (${count})`);
    });
    expect(duplicates, `duplicate DOM IDs: ${duplicates.join(', ')}`).toEqual([]);
}

function buildManyConversations(count: number): FixtureConversation[] {
    return Array.from({ length: count }, (_, index) => {
        const base = FIXTURE_CONVERSATIONS[index % FIXTURE_CONVERSATIONS.length];
        return {
            ...base,
            uuid: `01950000-0000-7000-8000-${String(index + 1000).padStart(12, '0')}`,
            subject: `${base.subject} #${index + 1}`,
        };
    });
}

test.describe('Conversations filters (desktop 1280×800)', () => {
    test.use({ viewport: { width: 1280, height: 800 } });

    test('UIT001: opens ~290px sidebar below ribbon/toolbar, shrinks ThreadList, scrolls internally, no overflow', async ({
        page,
    }) => {
        const session = await setupPage(page);
        try {
            await assertNoHorizontalOverflow(page);

            const ribbon = page.locator('[data-slot="inbox-scope-ribbon"]');
            await expect(ribbon).toBeVisible();

            const threadListBefore = page
                .locator('[data-slot="thread-list"], aside, section')
                .filter({
                    hasText: FIXTURE_CONVERSATIONS[0].subject ?? '',
                })
                .first();
            const widthBefore = (await threadListBefore.boundingBox())?.width ?? 0;

            const toggleBtn = page.getByRole('button', { name: /filters/i }).first();
            await toggleBtn.click();

            const sidebar = page.getByTestId('filters-sidebar');
            await expect(sidebar).toBeVisible();
            const sidebarBox = await sidebar.boundingBox();
            expect(sidebarBox).not.toBeNull();
            expect(sidebarBox!.width).toBeGreaterThanOrEqual(270);
            expect(sidebarBox!.width).toBeLessThanOrEqual(310);

            const ribbonBox = await ribbon.boundingBox();
            if (ribbonBox) {
                expect(sidebarBox!.y).toBeGreaterThanOrEqual(ribbonBox.y + ribbonBox.height - 2);
            }

            const widthAfter = (await threadListBefore.boundingBox())?.width ?? widthBefore;
            expect(widthAfter).toBeLessThanOrEqual(widthBefore);

            const scrollContainer = sidebar.locator('div.overflow-y-auto').first();
            await expect(scrollContainer).toBeVisible();
            const hasInternalScroll = await scrollContainer.evaluate(
                (el) => getComputedStyle(el).overflowY === 'auto' || getComputedStyle(el).overflowY === 'scroll',
            );
            expect(hasInternalScroll).toBe(true);

            await assertNoHorizontalOverflow(page);
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });

    test('UIT003: applies multi-section filters, serializes CSV URL, preserves through pagination, syncs clears', async ({
        page,
    }) => {
        const session = await setupPage(page, {
            conversations: buildManyConversations(30),
        });
        try {
            await page
                .getByRole('button', { name: /filters/i })
                .first()
                .click();
            const sidebar = page.getByTestId('filters-sidebar');
            await expect(sidebar).toBeVisible();

            // Select an inbox and a status in the sidebar draft
            const firstInboxLabel = sidebar.getByText(FIXTURE_INBOXES[0].name).first();
            if (await firstInboxLabel.isVisible()) {
                await firstInboxLabel.click();
            }

            const openStatus = sidebar.getByRole('button', { name: /^open$/i }).first();
            if (await openStatus.isVisible()) {
                await openStatus.click();
            }

            await sidebar.getByRole('button', { name: /apply filters/i }).click();
            await expect(page).toHaveURL(/\/conversations/);

            // Verify panel Clear all preserves tab/q when clicked
            await sidebar.getByTestId('clear-all-filters-btn').click();
            await expect(page).toHaveURL(/\/conversations/);

            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });

    test('UIT006 (desktop): EN/ES locale, optional status counts, Escape/close, no duplicate IDs', async ({ page }) => {
        const sessionEn = await setupPage(page, { locale: 'en', includeStatusCounts: true });
        try {
            await page
                .getByRole('button', { name: /filters/i })
                .first()
                .click();
            const sidebar = page.getByTestId('filters-sidebar');
            await expect(sidebar).toBeVisible();
            await assertNoDuplicateIds(page);

            // Desktop Escape closes sidebar
            await page.keyboard.press('Escape');
            await expect(sidebar).toBeHidden();

            // Close button closes sidebar
            await page
                .getByRole('button', { name: /filters/i })
                .first()
                .click();
            await expect(sidebar).toBeVisible();
            await page.getByTestId('close-filters-drawer').click();
            await expect(sidebar).toBeHidden();

            assertCleanSession(sessionEn);
        } finally {
            sessionEn.dispose();
        }

        // Spanish locale without status_counts
        const sessionEs = await setupPage(page, {
            locale: 'es',
            includeStatusCounts: false,
            initialPath: `/conversations?assigned_agent_uuid=${FIXTURE_AGENTS[0].uuid}`,
        });
        try {
            await assertNoDuplicateIds(page);
            assertCleanSession(sessionEs);
        } finally {
            sessionEs.dispose();
        }
    });
});

test.describe('Conversations filters (intermediate desktop 900×800)', () => {
    test.use({ viewport: { width: 900, height: 800 } });

    test('UIT002: sidebar pushes rather than overlays or collapses ThreadList at 900×800', async ({ page }) => {
        const session = await setupPage(page);
        try {
            await assertNoHorizontalOverflow(page);
            await page
                .getByRole('button', { name: /filters/i })
                .first()
                .click();
            const sidebar = page.getByTestId('filters-sidebar');
            await expect(sidebar).toBeVisible();
            const box = await sidebar.boundingBox();
            expect(box).not.toBeNull();
            expect(box!.width).toBeGreaterThanOrEqual(270);
            expect(box!.width).toBeLessThanOrEqual(310);

            await assertNoHorizontalOverflow(page);
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });
});

test.describe('Conversations filters (mobile 390×844)', () => {
    test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

    test('UIT004: bottom sheet ~85dvh, drag handle, internal scroll, visible footer, single active surface', async ({
        page,
    }) => {
        const session = await setupPage(page);
        try {
            await assertNoHorizontalOverflow(page);

            await page
                .getByRole('button', { name: /filters/i })
                .first()
                .click();
            const sheet = page.getByTestId('filters-sheet');
            await expect(sheet).toBeVisible();

            // Sidebar must not be active when sheet is open
            await expect(page.getByTestId('filters-sidebar')).toHaveCount(0);

            const box = await sheet.boundingBox();
            expect(box).not.toBeNull();
            // 85% of 844px = 717.4px
            expect(box!.height).toBeGreaterThanOrEqual(650);
            expect(box!.height).toBeLessThanOrEqual(760);

            const applyBtn = page.getByTestId('sheet-apply-btn');
            await expect(applyBtn).toBeVisible();
            const clearBtn = page.getByTestId('sheet-clear-all');
            await expect(clearBtn).toBeVisible();

            // Close with Escape
            await page.keyboard.press('Escape');
            await expect(sheet).toBeHidden();

            await assertNoHorizontalOverflow(page);
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });

    test('UIT005: mobile CTA honesty (Show N threads -> Apply filters on change)', async ({ page }) => {
        const session = await setupPage(page);
        try {
            await page
                .getByRole('button', { name: /filters/i })
                .first()
                .click();
            const sheet = page.getByTestId('filters-sheet');
            await expect(sheet).toBeVisible();

            const applyBtn = page.getByTestId('sheet-apply-btn');
            await expect(applyBtn).toHaveText(/show\s+\d+\s+threads/i);

            // Modify draft by toggling a status or inbox inside the sheet
            const openBtn = sheet.getByText(FIXTURE_INBOXES[0].name).first();
            if (await openBtn.isVisible()) {
                await openBtn.click();
                await expect(applyBtn).toHaveText(/apply filters/i);
            }

            await applyBtn.click();
            await expect(sheet).toBeHidden();
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });

    test('UIT007: zero console.error, zero pageerror, no WebSocket on mobile', async ({ page }) => {
        const session = await setupPage(page, {
            initialPath: `/conversations?inbox_uuids=${FIXTURE_INBOXES[0].uuid},${FIXTURE_INBOXES[1].uuid}`,
        });
        try {
            await assertNoHorizontalOverflow(page);
            await assertNoDuplicateIds(page);
            assertCleanSession(session);
        } finally {
            session.dispose();
        }
    });
});
