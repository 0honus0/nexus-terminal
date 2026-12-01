import assert from 'node:assert/strict';
import { test } from 'node:test';
import { MarketplaceOperationsSchema, type MarketplaceOperation } from '../../../src/marketplace/marketplace-types.js';
import {
	MarketplaceOperations,
	type MarketplaceOperationScope,
} from '../../../src/marketplace/node/marketplace-operations.js';

test('市场任务完成后拒绝迟到的进度，保持已发布的终态', async () => {
	const progress = Promise.withResolvers<MarketplaceOperationScope>();
	const finished = Promise.withResolvers<MarketplaceOperation>();
	const operations = new MarketplaceOperations(
		{
			register: () => ({
				publish(value) {
					const [operation] = MarketplaceOperationsSchema.parse(value);
					if (operation?.finishedAt) finished.resolve(operation);
				},
			}),
		},
		{ report() {} },
		new AbortController().signal,
		async (execute) => execute(),
	);
	const { id } = operations.submit({ action: 'clear-data', pluginId: '@test/plugin' }, undefined, async (scope) => {
		progress.resolve(scope);
		return null;
	});
	const settled = await finished.promise;
	assert.equal(settled.state, 'succeeded');
	const scope = await progress.promise;
	scope.commit();
	scope.step({ phase: 'register', pluginId: '@test/plugin' });
	scope.completePackage('@test/plugin');
	assert.deepEqual(operations.get(id), settled);
});
