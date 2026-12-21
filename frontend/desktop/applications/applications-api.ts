import type { LogApi } from '../../system/log/log-api.js';
import {
	effectScope,
	onScopeDispose,
	shallowReactive,
	shallowRef,
	watch,
	type VNode,
	type Ref,
	type ShallowRef,
} from 'vue';
import type { DesktopApi, DesktopTileProps } from '../home/desktop-api.js';
import { builtinWindowKey } from '../window/window-launcher-api.js';
import type { DesktopWindow, WindowApplication } from '../window/window-api.js';
import type { PluginIconAppearance } from '../../plugin/runtime/plugin-browser-api.js';
import type { PluginInventoryApi } from '../../plugin/registry/plugin-inventory-api.js';

type OpenApplication = (key: string) => DesktopWindow | undefined;

export interface DesktopBinding {
	readonly key: BuiltinApplication['key'];
	readonly desktop: DesktopApi;
	readonly inventory: PluginInventoryApi;
	readonly previewCount?: number;
	readonly icons: Readonly<Ref<ReadonlyMap<string, PluginIconAppearance>>>;
	readonly blocked: Readonly<Ref<ReadonlySet<string>>>;
	readonly hostVersion: string;
	readonly builtins: readonly BuiltinApplication[];
}

export interface BuiltinApplication extends WindowApplication {
	readonly key: `builtin:${string}`;
	description(): string;
	tile(props: DesktopTileProps): VNode;
	window(props: { minimized: boolean; openApplication: OpenApplication }): VNode;
	readonly recovery?: {
		open(pluginId: string, open: OpenApplication): void;
		window(props: { pluginId: string; openApplication: OpenApplication }): VNode;
	};
}

export type BindDesktop<Context> = (
	desktop: DesktopBinding,
	register: (view: Omit<BuiltinApplication, 'key'>) => void,
	context: Context,
) => void;

export interface DesktopModule<Context> {
	readonly order: number;
	load(): Promise<{ default: BindDesktop<Context> }>;
}

interface Entry<Context> extends DesktopModule<Context> {
	context: Context;
	id: string;
	binding: ShallowRef<BindDesktop<Context> | undefined>;
	pending?: Promise<void>;
}

/** 只缓存代码。每次挂载在新的 Vue 视图作用域内创建窗口和磁贴绑定。 */
export class Applications<Context> {
	readonly #entries = new Map<string, Entry<Context>>();

	constructor(private readonly log: Pick<LogApi, 'report'>) {}

	register(id: string, desktop: DesktopModule<Context>, context: Context) {
		if (this.#entries.has(id)) throw new Error('APPLICATION_DUPLICATE: ' + id);
		this.#entries.set(id, { ...desktop, id, context, binding: shallowRef<BindDesktop<Context>>() });
	}

	async preload(): Promise<void> {
		await Promise.all(
			[...this.#entries.values()].map((entry) => {
				if (entry.binding.value) return;
				return (entry.pending ??= this.#load(entry).finally(() => {
					entry.pending = undefined;
				}));
			}),
		);
	}

	async #load(entry: Entry<Context>) {
		for (let attempt = 0; attempt < 2; attempt++) {
			try {
				entry.binding.value = (await entry.load()).default;
				return;
			} catch {
				if (!attempt) await new Promise((resolve) => setTimeout(resolve, 300));
			}
		}
		this.#report(entry.id, 'APP_MODULE_LOAD_FAILED');
	}

	#report(pluginId: string, code: string) {
		this.log.report({ source: 'app', level: 'error', code, pluginId });
	}

	bind(input: Omit<DesktopBinding, 'builtins' | 'key'>) {
		const ordered = [...this.#entries.values()].sort((a, b) => a.order - b.order);
		const keys = ordered.map(({ id }) => builtinWindowKey(id));
		const builtins = shallowReactive<BuiltinApplication[]>([]);
		const entries = shallowReactive(new Map<string, BuiltinApplication>());
		const recovery = shallowRef<BuiltinApplication['recovery']>();

		for (const [index, { id, binding, context }] of ordered.entries()) {
			const key = keys[index];
			const scope = effectScope(true);

			const dispose = () => {
				try {
					scope.stop();
				} catch {
					this.#report(id, 'APP_MODULE_RELEASE_FAILED');
				}
			};

			onScopeDispose(dispose);

			const attach = (bind: BindDesktop<Context>) => {
				try {
					let view: Omit<BuiltinApplication, 'key'> | undefined;

					scope.run(() =>
						bind(
							{ ...input, builtins, key },
							(entry) => {
								if (view) throw new Error('APPLICATION_DUPLICATE: ' + id);
								view = entry;
							},
							context,
						),
					);
					if (!view) throw new Error('APPLICATION_BINDING_MISSING: ' + id);
					// Preserve reactive getters such as the current preferred window size.
					const app = Object.assign(view, { key });
					if (app.recovery && recovery.value) throw new Error('APPLICATION_RECOVERY_DUPLICATE');
					recovery.value ??= app.recovery;
					entries.set(key, app);
					const position = builtins.findIndex((item) => keys.indexOf(item.key) > index);
					builtins.splice(position < 0 ? builtins.length : position, 0, app);
				} catch {
					this.#report(id, 'APP_MODULE_BIND_FAILED');
					dispose();
				}
			};

			if (binding.value) attach(binding.value);
			else
				watch(
					binding,
					(bind) => {
						if (bind) attach(bind);
					},
					{ once: true },
				);
		}
		return { keys, builtins, entries, recovery };
	}
}
