import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
import type {
	MarketplaceInstallPlan,
	MarketplaceInstallStep,
	MarketplaceRepositorySource,
} from './marketplace-install-types.js';
import type { MarketplaceOperation, MarketplacePlugin } from './marketplace-types.js';
import type { MarketplaceInstalledStatus } from './marketplace-presentation.js';

export interface MarketplaceInstallDialogState {
	target: MarketplaceRepositorySource;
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
	installed?: readonly MarketplacePlugin[];
	loadingInstalled: boolean;
	launchKey?: string;
	presentations: ReadonlyMap<string, { status: MarketplaceInstalledStatus; configuration?: { key: string } }>;
}
