import type { PluginManifest } from '../../plugin/plugin-manifest-types.js';
import type { PluginReadiness, PluginRuntimeInfo } from '../../plugin/plugin-state-types.js';
import type {
	MarketplaceInstallPlan,
	MarketplaceInstallStep,
	MarketplaceRepositorySource,
} from '../marketplace-install-types.js';
import type { MarketplaceOperation, MarketplacePlugin } from '../marketplace-types.js';

export interface MarketplaceInstallDialogState {
	target: MarketplaceRepositorySource;
	targetPackage?: PluginManifest;
	plan?: MarketplaceInstallPlan;
	planning: boolean;
	requireConfirmation: boolean;
	nativeSteps: readonly MarketplaceInstallStep[];
	operation?: MarketplaceOperation;
	submissionFailed: boolean;
	submitting: boolean;
	busy: boolean;
	installed?: readonly MarketplacePlugin[];
	loadingInstalled: boolean;
	pluginRuntime?: ReadonlyMap<string, PluginRuntimeInfo>;
	applications: readonly { key: string; id: string; pluginId: string; readiness: PluginReadiness }[];
}
