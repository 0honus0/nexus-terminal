import assert from 'node:assert/strict';
import { glob, readFile } from 'node:fs/promises';
import { test } from 'node:test';

const cwd = new URL('../../../', import.meta.url);

test('跨模块样式和手势通过基础组件公开的部件定位', async () => {
	const hostParts = new Set<string>();
	const pluginParts = new Set<string>();
	for await (const file of glob(
		['frontend/ui/components/*.vue', '../plugin/plugins/*/src/browser/components/*.vue'],
		{ cwd },
	)) {
		const source = await readFile(new URL(file, cwd), 'utf8');
		const parts = file.startsWith('frontend/') ? hostParts : pluginParts;
		for (const [, name] of source.matchAll(/\sdata-ui-part="([a-z0-9-]+)"/gu)) parts.add(name);
	}

	// 单独检出本体也能运行。在联合工作区内同时检查插件前端源码。
	const roots = ['frontend', '../plugin/plugins/*/src'];
	const files = roots.map((root) => root + '/**/*.{vue,css,ts,js,mjs}');
	for await (const file of glob(files, { cwd, exclude: ['frontend/ui/**', '**/dist/**', '**/node_modules/**'] })) {
		const source = await readFile(new URL(file, cwd), 'utf8');
		assert.doesNotMatch(source, /\.ui-(?:action-card\b|[a-z0-9-]+(?:__|--)[a-z0-9-]+)/u, file);
		// 选中和展开语义由宿主组件提供，不要求 Reka 保持相同的 data-state。
		assert.doesNotMatch(source, /\[data-ui(?:-part)?=['"][a-z0-9-]+['"]\][^{}\n]*\[data-state[=\]]/u, file);
		assert.doesNotMatch(
			source,
			/\[data-ui-part=['"][a-z0-9-]+['"]\]\s*(?:>\s*)?(?:strong|svg|label|h[1-6])\b/u,
			file,
		);
		for (const [, name] of source.matchAll(/\[data-ui-part=['"]([^'"]+)['"]\]/gu))
			assert.ok(
				hostParts.has(name) || (!file.startsWith('frontend/') && pluginParts.has(name)),
				`${file} 使用了未公开的部件 ${name}`,
			);
	}
});
