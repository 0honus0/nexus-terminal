/** Inspect project-owned declarations. Imported constructors and framework callbacks retain their contracts. */
const functionTypes = new Set(['FunctionDeclaration', 'FunctionExpression', 'ArrowFunctionExpression']);

function unwrap(node) {
	while (node && ['TSAsExpression', 'TSSatisfiesExpression', 'TSNonNullExpression'].includes(node.type))
		node = node.expression;
	return node;
}

function enclosingFunction(node) {
	while (node && !functionTypes.has(node.type)) node = node.parent;
	return node;
}

function declarationName(fn) {
	if (fn.type === 'FunctionDeclaration') return fn.id?.name;
	if (fn.parent.type === 'VariableDeclarator') return fn.parent.id.name;
	if (['MethodDefinition', 'PropertyDefinition', 'Property'].includes(fn.parent.type)) return fn.parent.key.name;
}

// A class that only forwards constructor arguments through bind() is still a factory.
function isConstructionOnlyBinder(fn) {
	const method = fn.parent;
	if (method.key?.name !== 'bind' || method.parent?.type !== 'ClassBody') return false;
	if (fn.body.type === 'BlockStatement' && fn.body.body.length !== 1) return false;
	return method.parent.body.every(
		(member) =>
			member === method ||
			member.kind === 'constructor' ||
			(member.type === 'PropertyDefinition' && !member.value),
	);
}

export default {
	meta: {
		type: 'suggestion',
		schema: [],
		messages: {
			factory: 'Construct the concrete implementation in its owner. Remove the project-defined factory.',
			service: 'Give this stateful API an explicit owner instead of returning a table of service methods.',
		},
	},

	create(context) {
		const source = context.sourceCode;
		const hooks = new Set();
		const composables = new WeakSet();
		const candidates = [];

		function definitionOf(node) {
			if (node?.type !== 'Identifier') return;
			let scope = source.getScope(node);
			while (scope && !scope.set.has(node.name)) scope = scope.upper;
			return scope?.set.get(node.name)?.defs[0]?.node;
		}

		function isLocalFunction(node, fn) {
			const definition = definitionOf(node);
			if (!definition || enclosingFunction(definition.parent) !== fn) return false;
			return definition.type === 'FunctionDeclaration' || functionTypes.has(unwrap(definition.init)?.type);
		}

		function inspect(fn, expression) {
			const name = declarationName(fn);
			if (!name || fn.parent.override) return;
			const standalone = fn.type === 'FunctionDeclaration' || fn.parent.type === 'VariableDeclarator';
			const creator = /^(?:create|make|build)(?:[A-Z]|$)/u.test(name);
			const binder = !standalone && isConstructionOnlyBinder(fn);
			if (!standalone && !creator && !binder) return;
			let value = unwrap(expression);
			if (value?.type === 'ConditionalExpression') {
				inspect(fn, value.consequent);
				inspect(fn, value.alternate);
				return;
			}
			const alias = definitionOf(value);
			if (
				alias?.type === 'VariableDeclarator' &&
				alias.parent.kind === 'const' &&
				enclosingFunction(alias.parent) === fn
			)
				value = unwrap(alias.init);
			if (
				value?.type === 'CallExpression' &&
				value.callee.object?.name === 'Object' &&
				value.callee.property?.name === 'freeze'
			)
				value = unwrap(value.arguments[0]);
			if (
				(creator || binder) &&
				(!alias ||
					(fn.body.type === 'BlockStatement' &&
						fn.body.body.length === 2 &&
						fn.body.body[0] === alias.parent)) &&
				value?.type === 'NewExpression' &&
				(value.callee.type === 'ThisExpression' || definitionOf(value.callee))
			) {
				context.report({ node: value, messageId: 'factory' });
			} else if (
				value?.type === 'ObjectExpression' &&
				value.properties.some(
					(p) =>
						p.type === 'Property' &&
						(p.method ||
							['get', 'set'].includes(p.kind) ||
							functionTypes.has(unwrap(p.value)?.type) ||
							isLocalFunction(p.value, fn)),
				)
			)
				candidates.push({ fn, node: value });
		}

		return {
			ImportDeclaration(node) {
				if (!['vue', '@vueuse/core'].includes(node.source.value)) return;
				for (const specifier of node.specifiers) {
					const name = specifier.imported?.name;
					if (name && /^(?:on[A-Z]|use[A-Z]|watch|inject$|provide$)/u.test(name))
						hooks.add(specifier.local.name);
				}
			},

			CallExpression(node) {
				if (!hooks.has(node.callee.name)) return;
				const fn = enclosingFunction(node);
				if (fn && /^use[A-Z]/u.test(declarationName(fn))) composables.add(fn);
			},

			'ClassDeclaration, FunctionDeclaration, TSInterfaceDeclaration, TSTypeAliasDeclaration, VariableDeclarator'(
				node,
			) {
				if (/(?:^factory$|Factory$)/u.test(node.id?.name))
					context.report({ node: node.id, messageId: 'factory' });
			},

			ReturnStatement(node) {
				const fn = enclosingFunction(node);
				if (fn) inspect(fn, node.argument);
			},

			ArrowFunctionExpression(node) {
				if (node.expression) inspect(node, node.body);
			},

			'Program:exit'() {
				for (const { fn, node } of candidates)
					if (!composables.has(fn)) context.report({ node, messageId: 'service' });
			},
		};
	},
};
