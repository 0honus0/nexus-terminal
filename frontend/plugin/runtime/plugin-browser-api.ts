export { PluginScope } from '../services/plugin-api.js';

export { buildPluginDependencyGraph } from './plugin-dependencies.js';

export { resolveApplicationLabel } from '../contributions/plugin-context-api.js';

export {
	resolvePluginIcon,
	resolvePluginIconAppearance,
	type PluginIconAppearance,
} from '../contributions/plugin-icons-api.js';

export { PluginRuntime, type BrowserPluginTarget } from './plugin-runtime-api.js';

export { contributionPluginId } from '../contributions/plugin-contributions-api.js';

export type {
	PluginComponentEntry,
	PluginContributionList,
	PluginThemeEntry,
} from '../contributions/plugin-contributions-api.js';

export { PluginView, PluginViewScope } from '../contributions/plugin-view-api.js';

export type {
	PluginContextApi,
	PluginModuleApi,
	PluginSelfApi,
	PluginBackendState,
} from '../contributions/plugin-context-api.js';
