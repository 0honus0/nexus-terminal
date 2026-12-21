import { useEventListener, useMediaQuery } from '@vueuse/core';
import { nextTick, onScopeDispose, watch } from 'vue';
import { v4 as uuid } from 'uuid';
import { compactViewportQuery } from '../../platform/viewport/viewport-api.js';
import type { DismissLayer } from '../../ui/interaction/ui-dismiss-layer-api.js';

export function useDesktopHistory(layers: () => readonly DismissLayer[]): void {
	const compactTouch = useMediaQuery(`${compactViewportQuery} and (pointer: coarse)`);
	const session = uuid();
	const initial = history.state;
	// The previous desktop session may have left entries in place when the user reloaded.
	let depth =
		typeof initial?.nexusDesktop === 'string' && Number.isSafeInteger(initial.depth) && initial.depth > 0
			? initial.depth
			: 0;
	let returning = false;
	let blocked: DismissLayer | undefined;
	let disposed = false;

	function sync(): void {
		if (disposed || returning) return;
		const open = compactTouch.value ? layers() : [];
		// A dialog can reject dismissal while an operation is running. Allow further browser navigation.
		if (blocked && open.includes(blocked)) return;
		blocked = undefined;
		if (depth > open.length) {
			returning = true;
			history.go(open.length - depth);
		} else if (navigator.userActivation.hasBeenActive) {
			while (depth < open.length) {
				history.pushState({ nexusDesktop: session, depth: depth + 1 }, '');
				depth++;
			}
		}
	}

	watch([compactTouch, layers], sync, { immediate: true, flush: 'post' });
	useEventListener(window, 'popstate', ({ state }) => {
		const previous = depth;
		depth = state?.nexusDesktop === session ? state.depth : 0;
		if (returning) {
			returning = false;
			void nextTick(sync);
			return;
		}
		if (!compactTouch.value || blocked) return;
		for (const dismiss of layers().slice(depth, previous).reverse()) {
			if (!dismiss()) {
				blocked = dismiss;
				break;
			}
		}
	});
	onScopeDispose(() => {
		disposed = true;
		if (!returning && depth && history.state?.nexusDesktop === session) history.go(-depth);
	});
}
