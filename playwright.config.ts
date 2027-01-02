import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
    testDir: './e2e',
    testMatch: '**/*.spec.ts',
    outputDir: 'test-results/',
    reporter: [['list'], ['html', { outputFolder: 'playwright-report/', open: 'never' }]],
    use: {
        baseURL: 'http://localhost:4173',
    },
    projects: [
        {
            name: 'chromium-desktop',
            use: {
                ...devices['Desktop Chrome'],
                viewport: { width: 1280, height: 800 },
            },
        },
        {
            name: 'chromium-desktop-wide',
            use: {
                ...devices['Desktop Chrome'],
                viewport: { width: 1440, height: 900 },
            },
        },
        {
            name: 'chromium-desktop-intermediate',
            use: {
                ...devices['Desktop Chrome'],
                viewport: { width: 900, height: 800 },
            },
        },
        {
            name: 'chromium-mobile',
            use: {
                ...devices['Desktop Chrome'],
                viewport: { width: 390, height: 844 },
                isMobile: true,
                hasTouch: true,
            },
        },
    ],
    webServer: {
        command: 'npm run build && npm run preview',
        url: 'http://localhost:4173/manifest.json',
        reuseExistingServer: false,
        env: {
            VITE_REVERB_APP_KEY: '',
            VITE_REVERB_HOST: '',
            VITE_REVERB_PORT: '',
            VITE_REVERB_SCHEME: '',
        },
    },
});
