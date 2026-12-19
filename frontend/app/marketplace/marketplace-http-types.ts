import { z } from 'zod';
import { PluginRuntimeInfoSchema } from '../../plugin/runtime/plugin-state-types.js';
import {
	MarketplaceCatalogPluginSchema,
	MarketplaceRepositorySchema,
	MarketplaceRepositoryUrlSchema,
} from './marketplace-catalog-types.js';
import { MarketplaceInstallPlanSchema, MarketplaceRepositorySourceSchema } from './marketplace-install-types.js';
import {
	MarketplaceInstallAttemptSchema,
	MarketplaceOperationsSchema,
	MarketplaceRetainedDataSchema,
	MarketplaceUninstallChangeSchema,
	MarketplaceFrontendSchema,
	MarketplacePluginSchema,
	MarketplaceSetEnabledInputSchema,
} from './marketplace-types.js';

export const marketplaceFrontendPath = '/marketplace/frontends';

export const marketplaceFrontendBase = `/api${marketplaceFrontendPath}`;

export const marketplacePreloginPath = `${marketplaceFrontendPath}/prelogin`;

const MarketplacePreloginEntrySchema = MarketplaceFrontendSchema.extend({
	backend: PluginRuntimeInfoSchema.unwrap().pick({ runtime: true, readiness: true }).nullable(),
});

export const MarketplacePreloginSchema = z.strictObject({ items: z.array(MarketplacePreloginEntrySchema) });

export const MarketplacePluginListSchema = z.strictObject({ items: z.array(MarketplacePluginSchema) });

export const MarketplaceOperationListSchema = z.strictObject({ items: MarketplaceOperationsSchema });

export const MarketplaceRepositoryListSchema = z.strictObject({ items: z.array(MarketplaceRepositorySchema) });

export const MarketplaceAddRepositorySchema = z.strictObject({ url: MarketplaceRepositoryUrlSchema });

export const MarketplaceRepositoryParamsSchema = z.strictObject({ repositoryId: z.uuid() });

export const MarketplaceUpdateRepositorySchema = MarketplaceRepositoryParamsSchema.extend({
	url: MarketplaceRepositoryUrlSchema,
	label: z.string().trim().min(1),
});

export const MarketplaceCatalogListSchema = z.strictObject({ items: z.array(MarketplaceCatalogPluginSchema) });

export const MarketplacePlanInstallSchema = MarketplaceRepositorySourceSchema.extend({
	retry: z.boolean().optional(),
	recommendOptional: z.boolean().optional(),
	optionalServices: MarketplaceInstallPlanSchema.shape.optionalServices,
}).refine(
	({ retry, recommendOptional, optionalServices }) =>
		!recommendOptional || (!retry && optionalServices === undefined),
);

export type MarketplacePlanInstall = z.infer<typeof MarketplacePlanInstallSchema>;

export const MarketplaceConfirmInstallSchema = MarketplaceInstallPlanSchema.pick({
	target: true,
	optionalServices: true,
	revision: true,
}).extend({
	observationId: z.uuid().optional(),
});

export const MarketplaceUninstallPlanSchema = z.strictObject({
	pluginId: MarketplaceSetEnabledInputSchema.shape.pluginId,
	version: z.string(),
	revision: MarketplaceUninstallChangeSchema.shape.revision,
	dependents: z.array(z.string()),
	required: z.boolean(),
});

export const MarketplaceRuntimeImpactSchema = MarketplaceUninstallPlanSchema.omit({ required: true });

export const MarketplaceRetainedDataListSchema = z.strictObject({ items: z.array(MarketplaceRetainedDataSchema) });

export const MarketplaceInstallAttemptsSchema = z.strictObject({ items: z.array(MarketplaceInstallAttemptSchema) });
