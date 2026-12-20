import typescriptParser from '@typescript-eslint/parser';
import vueParser from 'vue-eslint-parser';
import functionSpacing from './function-spacing.mjs';
import noServiceFactory from './no-service-factory.mjs';

export default [
	{
		name: 'nexus/format-ignores',
		ignores: [
			'**/node_modules/**',
			'**/dist/**',
			'**/dist-components/**',
			'**/target/**',
			'**/coverage/**',
			'**/playwright-report/**',
			'**/test-results/**',
			'**/.vite/**',
			'**/.data/**',
			'**/.dev/**',
			'**/.artifacts/**',
		],
	},
	{
		name: 'nexus/function-spacing',
		files: ['**/*.{ts,tsx,js,jsx,mjs,cjs,vue}'],
		languageOptions: { ecmaVersion: 'latest', sourceType: 'module' },
		plugins: { 'nexus-style': functionSpacing },
		rules: { 'nexus-style/function-spacing': 'error' },
	},
	{
		name: 'nexus/service-construction',
		files: [
			'sdk/browser/**/*.ts',
			'frontend/**/*.{ts,js,mjs,vue}',
			'plugins/*/src/**/*.{ts,js,mjs,vue}',
			'shared/**/*.{ts,js,mjs,vue}',
		],
		ignores: ['**/*.d.ts'],
		plugins: { architecture: { rules: { 'no-service-factory': noServiceFactory } } },
		rules: { 'architecture/no-service-factory': 'error' },
	},
	{
		name: 'nexus/typescript-parser',
		files: ['**/*.{ts,tsx}'],
		languageOptions: {
			parser: typescriptParser,
			parserOptions: { ecmaFeatures: { jsx: true } },
		},
	},
	{
		name: 'nexus/vue-parser',
		files: ['**/*.vue'],
		languageOptions: {
			parser: vueParser,
			parserOptions: { parser: typescriptParser, extraFileExtensions: ['.vue'] },
		},
	},
	{
		name: 'nexus/contract-declaration-spacing',
		files: ['sdk/browser/**/*.{ts,tsx}', 'plugins/*/src/shared/**/*.{ts,tsx}'],
		rules: { 'nexus-style/function-spacing': ['error', { topLevelDeclarations: true }] },
	},
];
