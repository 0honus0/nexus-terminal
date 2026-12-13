import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { test } from 'node:test';

const require = createRequire(import.meta.url);
const tooling = createRequire(require.resolve('@nexus-terminal/format/eslint'));
const { ESLint } = tooling('eslint');

test('shared lint checks service construction in host, plugin and Vue production code', async () => {
	const lint = new ESLint();
	const service = 'class Session { close() {} }';
	const fixtures = [
		['frontend/sample.ts', 'type SessionFactory = () => Session', 1],
		['plugins/example/src/peer.ts', service + '; const makeSession = () => new Session()', 1],
		['frontend/sample.ts', 'class Session { static create() { return new this() } }', 1],
		['frontend/sample.ts', service + '; class Owner { static create = () => new Session() }', 1],
		[
			'frontend/sample.ts',
			service + '; function createSession() { const session = new Session(); return session }',
			1,
		],
		['frontend/sample.ts', service + '; class Adapter { bind() { return new Session() } }', 1],
		['frontend/sample.ts', service + '; class Adapter { bind() { return new Session() } close() {} }', 0],
		['frontend/sample.ts', 'function createPeer() { const value = { close() {} }; return value }', 1],
		[
			'frontend/sample.ts',
			'import { Graph } from "graphlib"; function buildGraph() { const graph = new Graph(); graph.setNode("A"); return graph }',
			0,
		],
		['frontend/sample.ts', 'function channel() { let n = 0; function send() { n++ }; return {send} }', 1],
		['frontend/sample.ts', 'const channel = () => Object.freeze({ close() {} })', 1],
		['frontend/sample.vue', '<script setup lang="ts">const channel = () => ({ close() {} })</script>', 1],
		['frontend/sample.ts', 'function createRecord() { return { bytes: 0, updatedAt: new Date() } }', 0],
		[
			'frontend/sample.ts',
			'import { watch } from "vue"; function useSelection() { watch(source, clear); return { clear() {} } }',
			0,
		],
		[
			'frontend/sample.ts',
			'import { EndpointsFactory } from "express-zod-api"; const api = new EndpointsFactory(config)',
			0,
		],
		[
			'frontend/sample.ts',
			service + '; class Adapter extends Dialect { override createSession() { return new Session() } }',
			0,
		],
		['tests/fixture.ts', 'function fixture() { return { close() {} } }', 0],
	] as const;
	for (const [filePath, text, expected] of fixtures) {
		const [result] = await lint.lintText(text, { filePath });
		const messages = result.messages as { ruleId: string | null; fatal?: boolean }[];
		assert.ok(!messages.some((message) => message.fatal), filePath + ' ' + text);
		assert.equal(
			messages.filter((message) => message.ruleId === 'architecture/no-service-factory').length,
			expected,
			text,
		);
	}
});
