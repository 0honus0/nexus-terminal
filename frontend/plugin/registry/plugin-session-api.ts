import { computed, shallowRef } from 'vue';
import type { AuthLoginEntry } from '../../system/auth/auth-plugin-api.js';
import { PluginRuntime, type PluginRuntimeOptions, type LinkedPluginIdentity } from '../runtime/plugin-runtime-api.js';
import { PluginInventoryApi, type InventoryProvider } from './plugin-inventory-api.js';
import { PluginFrontendSource } from './plugin-source-api.js';

/** One registry per browser application. Login may reuse public instances,
 * but logout always invalidates the previous inventory and active entries. */
export class PluginSession {
	readonly #plugins: PluginRuntime;
	readonly source: PluginFrontendSource;
	readonly #inventory = shallowRef<PluginInventoryApi>();
	#imports?: Promise<void>;
	#provider?: InventoryProvider;

	constructor(
		private readonly services: PluginRuntimeOptions['services'],
		private readonly signal: AbortSignal,
		private readonly installImports: () => Promise<void>,
	) {
		this.#plugins = new PluginRuntime({
			inventory: () => ({
				installed: this.#inventory.value?.byId.value,
				blocks: this.#inventory.value?.dependencyBlocks.value,
			}),

			services,
		});
		this.source = new PluginFrontendSource({
			log: this.services.log,

			sync: (targets, live) => this.#plugins.sync(targets, live),

			loadEntry: async (href, signal) => {
				const retryDelays = [300, 1200];
				for (let attempt = 0; ; attempt++) {
					try {
						await this.#prepareImports();
						signal.throwIfAborted();
						return await import(/* @vite-ignore */ href);
					} catch (cause) {
						signal.throwIfAborted();
						const delay = retryDelays[attempt];
						if (!(cause instanceof TypeError) || delay === undefined) throw cause;
						const waiting = AbortSignal.any([signal, AbortSignal.timeout(delay)]);
						await new Promise<void>((resolve) =>
							waiting.addEventListener('abort', () => resolve(), { once: true }),
						);
						signal.throwIfAborted();
					}
				}
			},
		});
	}

	registerInventory(provider: InventoryProvider) {
		if (this.#provider) throw new Error('DUPLICATE_INVENTORY_PROVIDER');
		this.#provider = provider;
	}

	requireInventory(): InventoryProvider {
		if (!this.#provider) throw new Error('MISSING_INVENTORY_PROVIDER');
		return this.#provider;
	}

	link(identity: LinkedPluginIdentity) {
		return this.#plugins.link(identity);
	}

	activateLinked(id: string) {
		this.#plugins.activateLinked(id);
	}

	// 其他贡献变化时保留原入口身份，避免中断正在进行的登录。
	readonly loginEntries = computed<readonly AuthLoginEntry[]>((previous) => {
		const methods: AuthLoginEntry[] = [];
		for (const entry of this.contributions.value) {
			if (entry.kind !== 'login') continue;
			const { id, label, icon, start, resume } = entry;
			const signal = entry.lifetime.signal;
			const current = previous?.find((method) => method.signal === signal && method.id === id);
			methods.push(current ?? { id, label, icon, start, resume, signal, pluginId: entry.context.self.id });
		}
		return methods;
	});

	get contributions() {
		return this.#plugins.contributions;
	}

	get statuses() {
		return this.#plugins.statuses;
	}

	get inventory() {
		return this.#inventory.value;
	}

	enter(signal: AbortSignal) {
		signal.throwIfAborted();
		const inventory = new PluginInventoryApi(signal, this.services.log, this.requireInventory());
		this.#inventory.value = inventory;
		signal.addEventListener(
			'abort',
			() => {
				if (this.#inventory.value === inventory) this.#inventory.value = undefined;
			},
			{ once: true },
		);
		void inventory.refresh();
		inventory.connect();
		this.prepare();
	}

	prepare() {
		if (!this.signal.aborted) void this.#prepareImports().catch(() => undefined);
	}

	#prepareImports(): Promise<void> {
		return (this.#imports ??= this.installImports().catch((cause: unknown) => {
			this.#imports = undefined;
			throw cause;
		}));
	}

	close() {
		return this.#plugins.close();
	}
}
