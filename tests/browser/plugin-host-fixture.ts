import {
	installedPluginsPath,
	settingsBase,
	settingsLayoutPath,
	settingsPinsPath,
	SettingsTopic,
	MarketplaceInventoryTopic,
	MarketplaceCleanupTopic,
	MarketplaceOperationsTopic,
} from '../fixtures/builtin-api.js';
import { randomUUID } from 'node:crypto';
import { chromium, test as base, type WebSocketRoute } from '@playwright/test';
import { pluginFrontendBase } from '../../frontend/plugin/registry/registry-http-types.js';
import { type MarketplaceOperation } from '../../frontend/app/marketplace/marketplace-types.js';
import { PluginFrontendsTopic } from '../../frontend/plugin/registry/registry-types.js';
import { MarketplacePluginId } from '../../frontend/app/marketplace/marketplace-types.js';
import { PluginRuntimeStateTopic, type PluginRuntimeInfo } from '../../frontend/plugin/services/plugin-state-types.js';
import {
	DesktopLayoutSnapshotSchema,
	type DesktopLayoutSnapshot,
	type DesktopLayout,
} from '../../frontend/system/layout/desktop-layout-types.js';
import { DockPinsChangeSchema } from '../../frontend/app/settings/settings-http-types.js';
import { defaultSettings, SettingsPatchSchema } from '../../frontend/system/preferences/settings-types.js';
import { StateCommandSchema, stateTopicKey, type StateTopic } from '../../frontend/system/state/state-ws-types.js';
import manifest from '../fixtures/plugins/test/package.json' with { type: 'json' };
import { testPluginEntry } from './frontend-fixture.js';

export { expect } from '@playwright/test';

interface HostFixture {
	setLayout(value: unknown): void;
	layout(): DesktopLayout | null;
	setPins(pins: string[]): void;
	pins(): string[];
	setRestartRequired(value: boolean): void;
	inventoryRevision(): string;
	changeInventory(): void;
	setPluginVersion(version: string | null): void;
	setOperations(operations: MarketplaceOperation[]): void;
	setRuntime(runtime: PluginRuntimeInfo[]): void;
}

const cdp = process.env.NEXUS_TEST_CDP;

export const browserTest = cdp
	? base.extend({
			browser: [
				async ({}, use) => {
					const browser = await chromium.connectOverCDP(cdp, { noDefaults: true });
					try {
						await use(browser);
					} finally {
						await browser.close();
					}
				},
				{ scope: 'worker' },
			],
		})
	: base;

export const test = browserTest.extend<{ host: HostFixture }>({
	async host({ page }, use) {
		const market = '/api/plugins/' + encodeURIComponent(MarketplacePluginId);
		const entry = pluginFrontendBase + '/' + encodeURIComponent(manifest.name);
		let saved: DesktopLayoutSnapshot = { revision: 0, layout: null };
		let preferences = { revision: 1, preferences: { ...defaultSettings } };
		let version: string | null = manifest.version;
		let inventoryRevision = 'initial';
		let operations: MarketplaceOperation[] = [];
		let restartRequired = false;
		let runtime: PluginRuntimeInfo[] = [];
		let socket: WebSocketRoute | undefined;
		const subscribed = new Set<string>();
		const topics = new Map<string, { instanceId: string; revision: number }>();

		function publish(topic: StateTopic, state: unknown): void {
			const key = stateTopicKey(topic);
			if (!subscribed.has(key)) return;
			const cursor = topics.get(key) ?? { instanceId: randomUUID(), revision: 0 };
			cursor.revision++;
			topics.set(key, cursor);
			socket?.send(JSON.stringify({ type: 'snapshot', topic, ...cursor, state }));
		}

		function publishPlugins(): void {
			publish(
				PluginFrontendsTopic,
				version
					? [
							{
								pluginId: manifest.name,
								version,
								dependsOn: {},
								hasBackend: false,
								entryURL: entry + '/' + version + '/index.js',
							},
						]
					: [],
			);
		}

		await page.route('**/api/auth/state', (route) =>
			route.fulfill({ json: { initialized: true, account: { id: 'owner', username: 'test' }, methods: [] } }),
		);

		function setPins(dockPins: string[]) {
			preferences = { revision: preferences.revision + 1, preferences: { ...preferences.preferences, dockPins } };
			publish(SettingsTopic, preferences);
		}

		await page.route('**' + settingsLayoutPath, async (route) => {
			if (route.request().method() === 'PUT') {
				const input = DesktopLayoutSnapshotSchema.parse(route.request().postDataJSON());
				if (input.revision !== saved.revision) return route.fulfill({ status: 409, json: saved });
				saved = { revision: saved.revision + 1, layout: input.layout };
			}
			await route.fulfill({ json: saved });
		});
		await page.route('**' + settingsPinsPath, async (route) => {
			const { keys, pinned } = DockPinsChangeSchema.parse(route.request().postDataJSON());
			const pins = new Set(preferences.preferences.dockPins);
			for (const key of keys) {
				if (pinned) pins.add(key);
				else pins.delete(key);
			}
			setPins([...pins]);
			await route.fulfill({ json: preferences });
		});
		await page.route('**' + settingsBase, async (route) => {
			if (route.request().method() === 'PATCH') {
				const patch = SettingsPatchSchema.parse(route.request().postDataJSON());
				preferences = {
					revision: preferences.revision + 1,
					preferences: { ...preferences.preferences, ...patch },
				};
				publish(SettingsTopic, preferences);
			}
			await route.fulfill({ json: preferences });
		});
		await page.route('**' + installedPluginsPath, (route) =>
			route.fulfill({ json: { revision: inventoryRevision, items: [] } }),
		);
		for (const path of [
			'/repositories',
			'/plugins',

			'/manager/operations',
			'/manager/retained-data',
			'/manager/install-attempts',
		])
			await page.route('**' + market + path, (route) => route.fulfill({ json: { items: [] } }));

		await page.route('**' + market + '/manager/cleanup', (route) => route.fulfill({ json: { restartRequired } }));

		await page.route('**' + entry + '/*/index.js', (route) =>
			route.fulfill({
				contentType: 'text/javascript',
				body: `export * from ${JSON.stringify(testPluginEntry)};`,
			}),
		);
		await page.routeWebSocket('**/api/state/ws', (client) => {
			socket = client;
			subscribed.clear();
			client.onMessage((raw) => {
				const { type, topic } = StateCommandSchema.parse(JSON.parse(String(raw)));
				const key = stateTopicKey(topic);
				if (type === 'unsubscribe') {
					subscribed.delete(key);
					return;
				}
				subscribed.add(key);
				if (key === stateTopicKey(PluginFrontendsTopic)) publishPlugins();
				else if (key === stateTopicKey(MarketplaceInventoryTopic)) publish(topic, inventoryRevision);
				else if (key === stateTopicKey(SettingsTopic)) publish(topic, preferences);
				else if (key === stateTopicKey(PluginRuntimeStateTopic)) publish(topic, runtime);
				else if (key === stateTopicKey(MarketplaceCleanupTopic)) publish(topic, { restartRequired });
				else if (key === stateTopicKey(MarketplaceOperationsTopic)) publish(topic, operations);
			});
		});
		await use({
			setLayout(layout) {
				saved = DesktopLayoutSnapshotSchema.parse({ revision: saved.revision + 1, layout });
			},

			layout: () => saved.layout,

			setPins,

			pins: () => preferences.preferences.dockPins ?? [],

			setRestartRequired(value) {
				restartRequired = value;
				publish(MarketplaceCleanupTopic, { restartRequired });
			},

			inventoryRevision: () => inventoryRevision,

			changeInventory() {
				inventoryRevision = randomUUID();
				publish(MarketplaceInventoryTopic, inventoryRevision);
			},

			setPluginVersion(next) {
				version = next;
				publishPlugins();
			},

			setOperations(next) {
				operations = next;
				publish(MarketplaceOperationsTopic, operations);
			},

			setRuntime(next) {
				runtime = next;
				publish(PluginRuntimeStateTopic, runtime);
			},
		});
	},
});
