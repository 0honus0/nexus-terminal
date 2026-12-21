import { animateMini, type AnimationPlaybackControls, type DOMKeyframesDefinition } from 'motion-v';
import { computed, inject, onScopeDispose, provide, watch, type InjectionKey, type Ref } from 'vue';
import { usePreferredReducedMotion } from '@vueuse/core';

export interface UiMotionSettings {
	readonly enabled: Readonly<Ref<boolean>>;
	readonly speed: Readonly<Ref<number>>;
}

const settingsKey: InjectionKey<UiMotionSettings> = Symbol('ui.motion');
const playing = new WeakMap<HTMLElement, { finish: () => void; properties: string[] }>();

export function finishUiMotion(element: HTMLElement): void {
	playing.get(element)?.finish();
}

/** UI owns the driver; the host supplies preferences without a UI → App dependency. */
export function provideUiMotion(settings: UiMotionSettings) {
	provide(settingsKey, Object.freeze({ ...settings }));
}

function cssPropertyName(key: string) {
	return key.startsWith('--') ? key : key.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`);
}

/** 当前生效的偏好，包含系统减少动态效果和设置页的速度预览。 */
export function useUiMotionSettings(): UiMotionSettings {
	return inject(
		settingsKey,
		() => {
			const reduced = usePreferredReducedMotion();
			return {
				enabled: computed(() => reduced.value !== 'reduce'),
				speed: computed(() => 1),
			};
		},
		true,
	);
}

/** Motion's native driver handles playback; Vue/REKA retain ownership of DOM and focus. */
export function useUiMotion() {
	const settings = useUiMotionSettings();
	const active = new Map<AnimationPlaybackControls, () => void>();

	function play(
		element: HTMLElement,
		frames: Keyframe[],
		duration: number,
		done: () => void = () => {},
		ease: [number, number, number, number] = [0.22, 1, 0.36, 1],
	) {
		const properties = Object.keys(frames.at(-1) ?? {}).filter(
			(key) => !['offset', 'easing', 'composite'].includes(key),
		);
		const previous = playing.get(element);
		const current = previous ? getComputedStyle(element) : undefined;
		const sampled = new Map(
			previous?.properties.map((key) => [key, current!.getPropertyValue(cssPropertyName(key))]),
		);
		previous?.finish();
		if (!settings.enabled.value || !element.animate) {
			done();
			return () => {};
		}
		// Vue owns the final styles. Release Motion's committed values before painting,
		// so percentages, drag positioning and theme tokens remain authoritative.
		const baseline = new Map(
			properties.map((key) => {
				const name = cssPropertyName(key);
				return [name, element.style.getPropertyValue(name)];
			}),
		);
		const keyframes = Object.fromEntries(
			properties.map((key) => [
				key,
				frames.map((frame, index) => (index === 0 && sampled.has(key) ? sampled.get(key) : frame[key])),
			]),
		) as DOMKeyframesDefinition;
		const animation = animateMini(element, keyframes, {
			duration: duration / 1000,
			ease,
		});
		animation.speed = settings.speed.value;
		let finished = false;

		function finish() {
			if (finished) return;
			finished = true;
			active.delete(animation);
			if (playing.get(element)?.finish === finish) playing.delete(element);
			animation.cancel();
			for (const [key, value] of baseline) {
				if (value) element.style.setProperty(key, value);
				else element.style.removeProperty(key);
			}
			done();
		}

		playing.set(element, { finish, properties });
		active.set(animation, finish);
		void animation.finished.then(finish, finish);
		return finish;
	}

	function fadeIn(element: HTMLElement): void {
		play(element, [{ opacity: 0.55 }, { opacity: 1 }], 140);
	}

	watch(
		settings.enabled,
		(enabled) => {
			if (!enabled) for (const finish of [...active.values()]) finish();
		},
		{ flush: 'sync' },
	);
	watch(
		settings.speed,
		(speed) => {
			for (const animation of active.keys()) animation.speed = speed;
		},
		{ flush: 'sync' },
	);
	onScopeDispose(() => {
		for (const finish of [...active.values()]) finish();
	});
	return { play, fadeIn, enabled: settings.enabled };
}
