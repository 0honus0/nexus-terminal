import { buildPluginDependencyGraph } from '../../plugin/runtime/plugin-browser-api.js';
import type { MarketplaceDependencyBlock, MarketplacePlugin } from './marketplace-types.js';

/** 按依赖距离查找可直接处理的受阻项，同一个根因只列一次。 */
export function marketplaceDependencyBlocks(
	installed: ReadonlyMap<string, MarketplacePlugin>,
): ReadonlyMap<string, readonly MarketplaceDependencyBlock[]> {
	const missing = new Set<string>();
	const roots: MarketplaceDependencyBlock[] = [];
	const identities = [...installed.values()].map(({ pluginId, enabled, dependsOn }) => {
		if (!enabled) roots.push({ pluginId, reason: 'disabled' });
		for (const id of Object.keys(dependsOn)) if (!installed.has(id)) missing.add(id);
		return { id: pluginId, dependsOn };
	});
	for (const id of missing) {
		identities.push({ id, dependsOn: {} });
		roots.push({ pluginId: id, reason: 'missing' });
	}
	const blocks = new Map<string, Set<MarketplaceDependencyBlock>>();
	if (!roots.length) return new Map();

	const graph = buildPluginDependencyGraph(identities);
	const queue = roots.map((block) => ({ id: block.pluginId, block }));
	for (let index = 0; index < queue.length; index++) {
		const { id, block } = queue[index]!;
		for (const consumer of graph.successors(id) ?? []) {
			if (!installed.get(consumer)?.enabled) continue;
			let affected = blocks.get(consumer);
			if (!affected) {
				affected = new Set();
				blocks.set(consumer, affected);
			}
			if (affected.has(block)) continue;
			affected.add(block);
			queue.push({ id: consumer, block });
		}
	}
	return new Map([...blocks].map(([id, affected]) => [id, [...affected]]));
}
