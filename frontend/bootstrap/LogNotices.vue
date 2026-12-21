<script setup lang="ts">
	import { computed } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiToastStack } from '../ui/components/ui-base-api.js';
	import type { UiToastItem } from '../ui/components/ui-component-types.js';
	import type { LogApi } from '../platform/log/log-api.js';

	const { log } = defineProps<{ log: Pick<LogApi, 'notices' | 'dismissNotice' | 'noticeMessage' | 'retryNotice'> }>();
	const { locale, rt, t, te } = useI18n({ useScope: 'global' });
	const items = computed<UiToastItem[]>(() =>
		log.notices.value.map((notice) => {
			const key = `notices.${notice.code}`;
			const message = log.noticeMessage(notice, locale.value);
			const params = { ...notice.params };
			return {
				id: notice.id,
				message: message
					? rt(message, params)
					: t(notice.useHostMessages && te(key) ? key : 'notices.operationFailed', params),
				actionLabel: notice.retry ? t('toast.retry') : undefined,
				tone:
					notice.level === 'error' || notice.level === 'fatal'
						? 'error'
						: notice.level === 'warn'
							? 'warning'
							: 'info',
			};
		}),
	);
</script>

<template>
	<UiToastStack
		:items="items"
		:label="t('toast.label')"
		:close-label="t('toast.close')"
		:expand-label="t('toast.expand')"
		:collapse-label="t('toast.collapse')"
		:position-label="(position, total) => t('toast.position', { position, total })"
		@dismiss="(id) => log.dismissNotice(String(id))"
		@action="(id) => log.retryNotice(String(id))"
	/>
</template>
