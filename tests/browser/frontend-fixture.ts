import { cp, mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { FullConfig } from '@playwright/test';
import vue from '@vitejs/plugin-vue';
import { build, preview } from 'vite';

const pluginDirectory = '__fixtures/test-plugin';
const browserEntry = fileURLToPath(new URL('../fixtures/plugins/test/src/browser/index.ts', import.meta.url));

export const testPluginEntry = '/' + pluginDirectory + '/bundle.js';

export function browserFrontendDirectory(): string {
	const directory = process.env.NEXUS_BROWSER_TEST_FRONTEND;
	if (!directory) throw new Error('The browser test frontend has not been built');
	return directory;
}

export async function copyTestPluginFrontend(destination: string): Promise<void> {
	await cp(join(browserFrontendDirectory(), pluginDirectory), destination, { recursive: true });
}

export default async function prepareBrowserFrontend(config: FullConfig) {
	const origin = new URL(config.projects[0].use.baseURL!);
	await using resources = new AsyncDisposableStack();
	const directory = await mkdtemp(join(tmpdir(), 'nexus-browser-frontend-'));
	resources.defer(() => rm(directory, { recursive: true, force: true }));
	const nodeEnv = process.env.NODE_ENV;
	try {
		await build({
			configFile: fileURLToPath(new URL('../../vite.config.ts', import.meta.url)),
			logLevel: 'error',
			build: { outDir: directory, emptyOutDir: true },
		});
		await build({
			configFile: false,
			publicDir: false,
			logLevel: 'error',
			plugins: [vue()],
			build: {
				lib: {
					entry: browserEntry,
					formats: ['es'],

					fileName: () => 'bundle.js',
				},
				outDir: join(directory, pluginDirectory),
				emptyOutDir: true,
				rollupOptions: { external: ['vue', 'vue-i18n', 'nexus-terminal/browser', 'nexus-terminal/browser/ui'] },
			},
		});
		// Mocked requests never reach the development backend.
		const server = await preview({
			configFile: false,
			logLevel: 'error',
			publicDir: false,
			build: { outDir: directory },
			preview: { host: origin.hostname, port: Number(origin.port), strictPort: true },
		});
		resources.defer(() => server.close());
		process.env.NEXUS_BROWSER_TEST_FRONTEND = directory;
		const cleanup = resources.move();
		return () => cleanup.disposeAsync();
	} finally {
		if (nodeEnv === undefined) delete process.env.NODE_ENV;
		else process.env.NODE_ENV = nodeEnv;
	}
}
