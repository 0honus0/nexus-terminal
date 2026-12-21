import { z } from 'zod';
import {
	PluginDisplayNameSchema,
	PluginIconSchema,
	PluginKindSchema,
	PluginManifestSchema,
	PluginPackageNameSchema,
} from '../runtime/plugin-manifest-types.js';
import { PluginRuntimeInfoSchema, PluginRuntimeIssueSchema } from '../services/plugin-state-types.js';

/** 浏览器可加载的产物；后端就绪状态由 plugin.runtime 提供。 */
export const PluginFrontendSchema = z.strictObject({
	pluginId: PluginPackageNameSchema,
	version: PluginManifestSchema.shape.version,
	dependsOn: PluginManifestSchema.shape.nexus.shape.dependsOn.unwrap(),
	optionalServices: PluginManifestSchema.shape.nexus.shape.optionalServices,
	entryURL: z.string().startsWith('/').nullable(),
	hasBackend: z.boolean(),
});

export type PluginFrontend = z.infer<typeof PluginFrontendSchema>;

export const PluginFrontendsSchema = z.array(PluginFrontendSchema);

export const PluginFrontendsTopic = { name: 'plugin.frontends' } as const;

export const RepositorySourceSchema = z.strictObject({
	kind: z.literal('repository'),
	repositoryId: z.uuid(),
	pluginId: PluginPackageNameSchema,
	version: PluginManifestSchema.shape.version,
});

export type RepositorySource = z.infer<typeof RepositorySourceSchema>;

export const InstalledPluginSourceSchema = z.discriminatedUnion('kind', [
	z.strictObject({ kind: z.literal('local') }),
	RepositorySourceSchema,
]);

const InstallationIssueSchema = z.enum([
	'PLUGIN_PACKAGE_MISSING',
	'PLUGIN_PACKAGE_IDENTITY_MISMATCH',
	'PLUGIN_PACKAGE_INVALID',
	'PLUGIN_FRONTEND_INVALID',
	'PLUGIN_BACKEND_INVALID',
	'PLUGIN_FETCH_FAILED',
]);

/** 启用意图持久化。运行状态和诊断来自本次宿主进程。 */
export const InstalledPluginSchema = z.strictObject({
	pluginId: z.string().min(1),
	version: z.string().min(1),
	kind: PluginKindSchema.nullable(),
	hasBackend: z.boolean().nullable(),
	dependsOn: PluginManifestSchema.shape.nexus.shape.dependsOn.unwrap(),
	optionalServices: PluginManifestSchema.shape.nexus.shape.optionalServices,
	icon: PluginIconSchema.optional(),
	displayName: PluginDisplayNameSchema.optional(),
	localizedNames: z.record(z.string(), PluginDisplayNameSchema).optional(),
	description: z.string().optional(),
	localizedDescriptions: z.record(z.string(), z.string()).optional(),
	source: InstalledPluginSourceSchema,
	enabled: z.boolean(),
	runtime: PluginRuntimeInfoSchema.nullable(),
	issue: InstallationIssueSchema.nullable(),
	blocked: PluginRuntimeIssueSchema.optional(),
});

export type InstalledPlugin = z.infer<typeof InstalledPluginSchema>;

export interface PluginDependencyBlock {
	readonly pluginId: string;
	readonly reason: 'disabled' | 'missing';
}
