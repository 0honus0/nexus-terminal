import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
import type { MarketplaceInstallPlan, MarketplaceInstallStep } from './marketplace-install-types.js';
import type { RepositorySource } from '../../plugin/registry/registry-types.js';
import type { MarketplaceOperation } from './marketplace-types.js';
import type { InstalledPlugin } from '../../plugin/registry/registry-types.js';
import type { PluginStatuses } from '../../plugin/runtime/plugin-status-api.js';

export interface MarketplaceInstallDialogState {
	target: RepositorySource;
	targetPackage?: PluginManifest;
	optionalPackages?: ReadonlyMap<string, PluginManifest>;
	selectedOptionalServices?: readonly string[];
	plan?: MarketplaceInstallPlan;
	planning: boolean;
	requireConfirmation: boolean;
	nativeSteps: readonly MarketplaceInstallStep[];
	operation?: MarketplaceOperation;
	submissionFailed: boolean;
	submitting: boolean;
	busy: boolean;
	installed?: readonly InstalledPlugin[];
	loadingInstalled: boolean;
	pluginStatuses: PluginStatuses;
}
