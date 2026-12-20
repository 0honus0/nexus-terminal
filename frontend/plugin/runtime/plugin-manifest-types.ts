import valid from 'semver/functions/valid.js';
import validRange from 'semver/ranges/valid.js';
import validatePackageName from 'validate-npm-package-name';
import { z } from 'zod';

const PluginEntrySchema = z
	.strictObject({
		backend: z.string().min(1).optional(),
		frontend: z.string().min(1).optional(),
	})
	.refine(({ backend, frontend }) => backend !== undefined || frontend !== undefined, 'PLUGIN_ENTRY_REQUIRED');

// 与宿主 semver 的范围长度及分组上限一致。npm 会把空分组解释为任意版本。
const VersionRangeSchema = z
	.string()
	.min(1)
	.max(512)
	.refine((range) => {
		const groups = range.split('||');
		return (
			range === range.trim() &&
			groups.length <= 32 &&
			groups.every((group) => group.trim()) &&
			validRange(range) !== null
		);
	});

export const PluginPackageNameSchema = z
	.string()
	.min(1)
	.max(214)
	.refine((name) => validatePackageName(name).validForNewPackages);

export const PluginDisplayNameSchema = z
	.string()
	.min(1)
	.max(128)
	.refine((name) => name === name.trim());

export const PluginKindSchema = z.enum(['application', 'extension']);

export const PluginIconSchema = z
	.string()
	.max(64)
	.regex(/^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/u);

const LoginSegmentSchema = z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/u);

const LoginSpecSchema = z
	.strictObject({
		id: LoginSegmentSchema,
		start: LoginSegmentSchema,
		finish: LoginSegmentSchema,
		redirect: z.boolean().optional(),
	})
	.refine(({ id, start, finish }) => id !== 'password' && start !== finish);

const PluginProvidersSchema = z.record(PluginPackageNameSchema, VersionRangeSchema);

export function validOptionalServices(
	id: string,
	dependsOn: Readonly<Record<string, string>> = {},
	optionalServices: Readonly<Record<string, string>> = {},
): boolean {
	return Object.keys(optionalServices).every((provider) => provider !== id && !Object.hasOwn(dependsOn, provider));
}

const PlatformListSchema = z.union([z.string(), z.array(z.string())]);

/** 目录、安装和加载使用同一份清单校验。运行环境及入口文件由消费者另外检查。 */
export const PluginManifestSchema = z
	.looseObject({
		name: PluginPackageNameSchema,
		version: z
			.string()
			.max(256)
			.refine((version) => version === version.trim() && !version.startsWith('v') && valid(version) !== null),
		description: z.string().optional(),
		displayName: PluginDisplayNameSchema.optional(),
		type: z.literal('module'),
		peerDependencies: z.object({ 'nexus-terminal': VersionRangeSchema }).catchall(z.string()),
		engines: z.looseObject({ node: VersionRangeSchema.optional() }).optional(),
		os: PlatformListSchema.optional(),
		cpu: PlatformListSchema.optional(),
		libc: PlatformListSchema.optional(),
		nexus: z.looseObject({
			kind: PluginKindSchema,
			icon: PluginIconSchema.optional(),
			entry: PluginEntrySchema,
			dependsOn: PluginProvidersSchema.optional(),
			optionalServices: PluginProvidersSchema.optional(),
			requiredFor: z.array(z.string().min(1)).optional(),
			mandatory: z.boolean().optional(),
			i18n: z
				.record(
					z.string(),
					z.object({ description: z.string().optional(), displayName: PluginDisplayNameSchema.optional() }),
				)
				.optional(),
			login: LoginSpecSchema.optional(),
			prelogin: z.boolean().optional(),
		}),
	})
	.refine(
		({ nexus }) =>
			(!nexus.login || (!!nexus.entry.backend && !!nexus.entry.frontend && !nexus.prelogin)) &&
			(!nexus.prelogin || !!nexus.entry.frontend),
		{ path: ['nexus', 'login'], message: 'PLUGIN_LOGIN_INVALID' },
	)
	.refine(({ name, nexus }) => !Object.hasOwn(nexus.dependsOn ?? {}, name), {
		path: ['nexus', 'dependsOn'],
		message: 'PLUGIN_SELF_DEPENDENCY',
	})
	.refine(
		({ name, nexus }) =>
			(!Object.keys(nexus.optionalServices ?? {}).length || nexus.entry.frontend !== undefined) &&
			validOptionalServices(name, nexus.dependsOn, nexus.optionalServices),
		{ path: ['nexus', 'optionalServices'], message: 'PLUGIN_OPTIONAL_SERVICES_INVALID' },
	);

export type PluginManifest = z.infer<typeof PluginManifestSchema>;
