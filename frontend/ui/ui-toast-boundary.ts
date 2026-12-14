import { autoUpdate } from '@floating-ui/vue';
import { ref, shallowReactive, watch, type ObjectDirective, type Ref } from 'vue';

// 各层自行登记常驻操作区，通知不依赖窗口或插件的私有布局。
const boundaries = shallowReactive(new Set<HTMLElement>());

export const vToastBoundary: ObjectDirective<HTMLElement> = {
	mounted(element) {
		boundaries.add(element);
	},

	unmounted(element) {
		boundaries.delete(element);
	},
};

function clearance(stack: HTMLElement, regions: HTMLElement[], viewportBottom: number) {
	const target = regions.findLast(
		(region) => region.getClientRects().length && !region.closest('[hidden], [inert], [aria-hidden="true"]'),
	);
	if (!target) return 0;

	// offsetTop 不含 translate，始终从标题栏和安全区确定的原始位置测量，避免反复跳动。
	const top = stack.offsetTop;
	const height = stack.offsetHeight;
	const rect = target.getBoundingClientRect();
	if (rect.top >= top + height + 8 || rect.bottom <= top) return 0;

	// 抽屉标题下若紧接一排操作，避开关闭按钮时不要转而盖住工具栏。
	const toolbar = target
		.closest('[data-ui="dialog"]')
		?.querySelector('[data-ui-part="dialog-body"] :is(header, [role="toolbar"], [data-ui="toolbar"])');
	const bar = toolbar?.getBoundingClientRect();
	let start = rect.bottom + 6;
	if (bar && bar.top < start + height && bar.bottom > start && toolbar?.querySelector('button, input'))
		start = bar.bottom + 6;

	const last = window.innerHeight - viewportBottom - height - 8;
	return Math.max(0, Math.min(start, last) - top);
}

export function useToastClearance(
	card: Ref<HTMLElement | undefined>,
	compact: Readonly<Ref<boolean>>,
	viewportTop: Ref<number>,
	viewportBottom: Ref<number>,
) {
	const shift = ref(0);
	watch(
		[card, compact, () => [...boundaries], viewportTop, viewportBottom],
		([element, narrow, regions, , bottom], _, onCleanup) => {
			shift.value = 0;
			const stack = element?.closest<HTMLElement>('[data-ui="toast-stack"]');
			if (!narrow || !stack) return;

			const update = () => {
				shift.value = clearance(stack, regions, bottom);
			};

			const stop = regions.map((region) => autoUpdate(region, stack, update));
			onCleanup(() => stop.forEach((dispose) => dispose()));
		},
		{ flush: 'post' },
	);
	return shift;
}
