import inertia from '@inertiajs/vite';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import laravel from 'laravel-vite-plugin';
import { defineConfig, lazyPlugins } from 'vite-plus';

export default defineConfig(({ isSsrBuild }) => ({
    lint: {
        ignorePatterns: [
            'public/**',
            'bootstrap/ssr/**',
            'storage/**',
            '.agents/**',
            '.pi/**',
            '.sdd/**',
            'compose.yaml',
            'docs/**',
        ],
        options: { denyWarnings: true, typeAware: true, typeCheck: true },
    },
    fmt: {
        printWidth: 120,
        tabWidth: 4,
        singleQuote: true,
        ignorePatterns: ['**/*.md', 'resources/views/**', '.agents/**', '.pi/**', '.sdd/**', 'compose.yaml', 'docs/**'],
    },
    plugins: lazyPlugins(() => [
        laravel({
            input: ['resources/css/app.css', 'resources/js/app.tsx'],
            refresh: false,
            detectTls: false,
        }),
        inertia(),
        {
            name: 'exclude-inertia-test-pages',
            transform(code, id) {
                if (!id.endsWith('/resources/js/app.tsx') || !code.includes('import.meta.glob([')) {
                    return null;
                }
                const updated = code.replace(
                    'import.meta.glob([',
                    "import.meta.glob(['!./pages/**/*.test.{ts,tsx}', '!./Pages/**/*.test.{ts,tsx}', '!./pages/**/*.spec.{ts,tsx}', '!./Pages/**/*.spec.{ts,tsx}', '!./e2e/**', ",
                );
                return updated === code ? null : { code: updated, map: null };
            },
        },
        react(),
        tailwindcss(),
    ]),
    ssr: isSsrBuild ? { noExternal: true } : undefined,
    server: {
        host: 'localhost',
        watch: { ignored: ['**/storage/**'] },
    },
}));
