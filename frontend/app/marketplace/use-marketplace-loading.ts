import { useTimeoutFn } from '@vueuse/core';
import { computed, watch, type Ref } from 'vue';

export function useMarketplaceLoading(pending: Readonly<Ref<boolean>>, delay = 165) {
	const { isPending, start, stop } = useTimeoutFn(() => {}, delay, { immediate: false });
	watch(pending, (loading) => (loading ? start() : stop()), { immediate: true, flush: 'sync' });
	return computed(() => pending.value && !isPending.value);
}
