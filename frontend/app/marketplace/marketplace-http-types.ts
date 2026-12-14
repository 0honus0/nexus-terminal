import { z } from 'zod';
import { PluginRuntimeInfoSchema } from '../../plugin/runtime/plugin-state-types.js';
import {
	MarketplaceCatalogPluginSchema,
	MarketplaceRepositorySchema,
	MarketplaceRepositoryUrlSchema,
} from './marketplace-catalog-types.js';
import { MarketplaceInstallPlanSchema, MarketplaceRepositorySourceSchema } from './marketplace-install-types.js';
import {
	MarketplaceClearDataChangeSchema,
	MarketplaceInstallAttemptSchema,
	MarketplaceOperationsSchema,
	MarketplaceRetainedDataSchema,
	MarketplaceUninstallChangeSchema,
	MarketplaceFrontendSchema,
	MarketplacePluginSchema,
	MarketplaceSetEnabledInputSchema,
	validMarketplaceEnabledImpact,
} from './marketplace-types.js';

export const marketplaceFrontendPath = '/marketplace/frontends';

export const marketplaceFrontendBase = `/api${marketplaceFrontendPath}`;

export const marketplacePreloginPath = `${marketplaceFrontendPath}/prelogin`;

const MarketplacePreloginEntrySchema = MarketplaceFrontendSchema.extend({
	backend: PluginRuntimeInfoSchema.unwrap().pick({ runtime: true, readiness: true }).nullable(),
});

export const MarketplacePreloginSchema = z.strictObject({ items: z.array(MarketplacePreloginEntrySchema) });

export type MarketplacePrelogin = z.infer<typeof MarketplacePreloginSchema>;

const AssetSegmentSchema = z
	.string()
	.min(1)
	.max(255)
	.refine((value) => !value.startsWith('.') && !/[\\/\p{Cc}]/u.test(value));

export const MarketplaceFrontendAssetParamsSchema = MarketplaceFrontendSchema.pick({ pluginId: true }).extend({
	revision: z.string().regex(/^[a-f0-9]{64}$/u),
	asset: z.array(AssetSegmentSchema).min(1),
});

export const MarketplacePluginListSchema = z.strictObject({ items: z.array(MarketplacePluginSchema) });

export const MarketplacePluginParamsSchema = MarketplaceSetEnabledInputSchema.pick({ pluginId: true });

export const MarketplaceSetEnabledSchema = MarketplaceSetEnabledInputSchema.extend({
	observationId: z.uuid().optional(),
}).refine(validMarketplaceEnabledImpact, { path: ['impactRevision'] });

export const MarketplaceOperationParamsSchema = z.strictObject({ operationId: z.uuid() });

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
	pluginId: MarketplacePluginParamsSchema.shape.pluginId,
	version: z.string(),
	revision: MarketplaceUninstallChangeSchema.shape.revision,
	dependents: z.array(z.string()),
	required: z.boolean(),
});

export const MarketplaceRuntimeImpactSchema = MarketplaceUninstallPlanSchema.omit({ required: true });

export const MarketplaceUninstallSchema = MarketplaceUninstallChangeSchema.omit({ action: true }).extend({
	observationId: z.uuid().optional(),
});

export const MarketplaceClearDataSchema = MarketplaceClearDataChangeSchema.omit({ action: true }).extend({
	observationId: z.uuid().optional(),
});

export const MarketplaceRetainedDataListSchema = z.strictObject({ items: z.array(MarketplaceRetainedDataSchema) });

export const MarketplaceInstallAttemptsSchema = z.strictObject({ items: z.array(MarketplaceInstallAttemptSchema) });
