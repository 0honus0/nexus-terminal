import assert from 'node:assert/strict';
import { readdir, readFile } from 'node:fs/promises';
import { join, posix, relative, sep } from 'node:path';
import { isBuiltin } from 'node:module';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { Graph, alg } from '@dagrejs/graphlib';
import ts from 'typescript';
import { parse } from 'vue/compiler-sfc';

const frontend = fileURLToPath(new URL('../../../frontend/', import.meta.url));
const entries = (await readdir(frontend, { recursive: true, withFileTypes: true }))
	.map((entry) => ({
		path: relative(frontend, join(entry.parentPath, entry.name)).split(sep).join('/'),
		directory: entry.isDirectory(),
	}))
	.filter(({ path }) => !path.startsWith('bootstrap/dist/'));

const browserSdk = '../sdk/browser';
const sdkEntries = [browserSdk + '/index.ts', browserSdk + '/ui-api.ts'];
const files = new Set(entries.filter((entry) => !entry.directory).map((entry) => entry.path));
for (const entry of await readdir(join(frontend, browserSdk), { recursive: true, withFileTypes: true })) {
	if (entry.isFile()) files.add(relative(frontend, join(entry.parentPath, entry.name)).split(sep).join('/'));
}

/** 启动层是唯一装配入口。其余模块按职责分组。 */
const groups = new Set(['bootstrap', 'app', 'hostapi', 'infra', 'system', 'plugin', 'desktop', 'ui']);

function moduleName(path: string): string {
	if (path.startsWith(browserSdk + '/')) return browserSdk;
	const [group, child] = path.split('/');
	return group === 'bootstrap' || group === 'hostapi' ? group : group + '/' + child;
}

test('前端根目录按模块分组，禁止恢复 browser 和 node 分层', async () => {
	assert.ok(!(await readdir(join(frontend, '..'))).includes('src'), '宿主源码应在 frontend 下按模块组织');
	for (const { path, directory } of entries) {
		if (path === 'AGENTS.md' && !directory) continue;
		assert.ok(groups.has(path.split('/')[0]), path);
		if (!directory) {
			const owner = moduleName(path);
			assert.ok(path.startsWith(owner + '/'), path);
			if (/-(?:api|types)\.ts$/u.test(path)) assert.equal(posix.dirname(path), owner, path);
		}
		assert.doesNotMatch(path, /(?:^|\/)(?:browser|node)(?:\/|$)|\.(?:browser|node)\.[^/]+$/u);
	}
	for (const entry of [
		'bootstrap/main.ts',
		...sdkEntries,
		'plugin/runtime/plugin-browser-api.ts',
		'plugin/registry/plugin-source-api.ts',
		'hostapi/app-api.ts',
		'bootstrap/modules.ts',
	])
		assert.ok(files.has(entry), entry);
});

/** 模块和文件都检查类型依赖。启动加载只跟踪静态运行时导入。 */
function runtimeImport(node: ts.Statement): string | undefined {
	if (!ts.isImportDeclaration(node) && !ts.isExportDeclaration(node)) return;
	if (!node.moduleSpecifier || !ts.isStringLiteral(node.moduleSpecifier)) return;

	if (ts.isExportDeclaration(node)) {
		const items = node.exportClause && ts.isNamedExports(node.exportClause) ? node.exportClause.elements : [];
		if (node.isTypeOnly || (items.length && items.every((item) => item.isTypeOnly))) return;
	} else {
		const clause = node.importClause;
		const named = clause?.namedBindings;
		const items = named && ts.isNamedImports(named) ? named.elements : [];
		if (clause?.isTypeOnly || (!clause?.name && items.length && items.every((item) => item.isTypeOnly))) return;
	}
	return node.moduleSpecifier.text;
}

test('前端只依赖公开契约，禁止循环、倒引 SDK、加载插件实现、测试夹具或 Node 模块', async () => {
	const graph = new Graph({ directed: true });
	const modules = new Graph({ directed: true });
	const initial = new Graph({ directed: true });
	const violations: string[] = [];
	for (const from of files) {
		if (!/\.(?:[cm]?[jt]s|vue|css)$/u.test(from)) continue;
		const text = await readFile(join(frontend, from), 'utf8');
		const vue = from.endsWith('.vue') ? parse(text, { filename: from }).descriptor : undefined;
		const script = vue
			? [vue.script?.content, vue.scriptSetup?.content].join('\n')
			: from.endsWith('.css')
				? ''
				: text;
		if (from.startsWith('app/') && script.includes('/api/plugins/'))
			violations.push(from + ' embeds a plugin endpoint');
		const ast = ts.createSourceFile(from, script, ts.ScriptTarget.Latest, false, ts.ScriptKind.TS);
		const direct = new Set(ast.statements.map(runtimeImport));
		const runtime = new Set(direct);

		function collectDynamic(node: ts.Node): void {
			if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) {
				const [target] = node.arguments;
				if (target && ts.isStringLiteralLike(target)) runtime.add(target.text);
			}
			ts.forEachChild(node, collectDynamic);
		}

		collectDynamic(ast);
		if (from === 'plugin/loader/plugin-loader-api.ts')
			for (const file of files) {
				if (/^app\/[^/]+\/module-api\.ts$/u.test(file)) {
					direct.add('../../' + file);
					runtime.add('../../' + file);
				}
			}
		if (vue?.script?.src) runtime.add(vue.script.src);
		const styles = vue?.styles ?? (from.endsWith('.css') ? [{ content: text, src: undefined }] : []);
		for (const style of styles) {
			if (style.src) runtime.add(style.src);
			for (const [, path] of style.content.matchAll(/@import\s+(?:url\(\s*)?['"]?([^'")\s;]+)/gu))
				runtime.add(path);
		}

		const imports = new Set(runtime);
		for (const item of ts.preProcessFile(script, true, true).importedFiles) imports.add(item.fileName);
		for (const id of imports) {
			if (!id) continue;
			if (!id.startsWith('.')) {
				if (isBuiltin(id) || /^(?:node:|\/|@nexus-terminal\/|nexus-terminal(?:\/|$))/u.test(id))
					violations.push(`${from} → ${id}`);
				continue;
			}
			const base = posix.relative('frontend', posix.join('frontend', posix.dirname(from), id));
			// 桌面仅读取宿主版本。其他相对依赖必须由前端源码提供，不能来自测试或插件仓库。
			if (from === 'bootstrap/context.ts' && base === '../package.json') continue;
			const to = [base, base.replace(/\.js$/u, '.ts'), base + '.ts', posix.join(base, 'index.ts')].find((path) =>
				files.has(path),
			);
			if (!to) {
				violations.push(`${from} → ${base}`);
				continue;
			}
			graph.setEdge(from, to);
			if (direct.has(id)) initial.setEdge(from, to);
			const owner = moduleName(to);
			const source = moduleName(from);
			if (source === owner) continue;
			modules.setEdge(source, owner);

			const low = source.startsWith('infra/');
			const ui = source.startsWith('ui/');
			const system = source.startsWith('system/');
			if (
				owner === 'bootstrap' ||
				(source.startsWith('app/') &&
					['infra/http', 'infra/ws', 'system/state', 'system/log'].includes(owner)) ||
				(owner.startsWith('app/') &&
					(from !== 'plugin/loader/plugin-loader-api.ts' || !to.endsWith('/module-api.ts'))) ||
				(owner === 'hostapi' &&
					source !== 'plugin/loader' &&
					source !== 'bootstrap' &&
					!source.startsWith('app/')) ||
				(low && !owner.startsWith('infra/')) ||
				(ui && !owner.startsWith('infra/') && !owner.startsWith('ui/')) ||
				(system && owner.startsWith('ui/') && source !== 'system/appearance') ||
				((low || ui || system) && owner.startsWith('plugin/')) ||
				((low || ui || system || source.startsWith('plugin/')) && owner.startsWith('desktop/'))
			)
				violations.push(from + ' → ' + to);
			if (owner === 'ui/styles' && source.startsWith('ui/') && to.endsWith('.css')) continue;
			// 仅 import map 装配点可引用 SDK 对外发布的两个入口。
			if (owner === browserSdk) {
				if (from === 'bootstrap/plugin-imports.ts' && sdkEntries.includes(to)) continue;
			} else if (posix.dirname(to) === owner && /-(?:api|types)\.ts$/u.test(to)) continue;
			violations.push(`${from} → ${to}`);
		}
	}
	assert.deepEqual(violations, []);
	assert.deepEqual(alg.findCycles(graph), []);
	assert.deepEqual(alg.findCycles(modules), []);
	// 启动可静态引用业务文案和服务，应用界面等桌面动态加载后才需要。
	const startup = alg.preorder(initial, ['bootstrap/main.ts']);
	assert.deepEqual(
		startup.filter((path) => path.startsWith('app/') && path.endsWith('.vue')),
		[],
	);
});
