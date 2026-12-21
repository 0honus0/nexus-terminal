<script setup lang="ts">
	import UiScrollArea from './UiScrollArea.vue';
	import UiTransition from './UiTransition.vue';
	import { computed, ref, type VNodeChild } from 'vue';
	import { unrefElement } from '@vueuse/core';
	import {
		DropdownMenuRoot,
		DropdownMenuTrigger,
		DropdownMenuPortal,
		DropdownMenuContent,
		DropdownMenuItem,
		DropdownMenuSeparator,
	} from 'reka-ui';
	import type { UiDropdownMenuProps } from './ui-component-types.js';
	import { useTransientOverlay } from '../interaction/ui-overlay-api.js';
	import '../styles/ui-menu.css';
	const props = withDefaults(defineProps<UiDropdownMenuProps>(), { align: 'end', transition: 'none' });
	const emit = defineEmits<{ select: [id: string] }>();
	defineSlots<{ default: () => VNodeChild }>();
	const open = defineModel<boolean>('open', { default: false });
	const trigger = ref<InstanceType<typeof DropdownMenuTrigger>>();
	const unavailable = computed(() => !!props.disabled || !props.items.length);
	const overlay = useTransientOverlay(open, unavailable);

	const select = (id: string) => overlay.select(unrefElement(trigger), () => emit('select', id));
</script>
<template>
	<DropdownMenuRoot v-model:open="open" :modal="false">
		<DropdownMenuTrigger ref="trigger" as-child :disabled="unavailable"><slot /></DropdownMenuTrigger>
		<DropdownMenuPortal :to="overlay.target.value">
			<UiTransition :preset="transition === 'fade' ? 'fade' : 'none'"
				><DropdownMenuContent
					v-if="open"
					force-mount
					data-ui="dropdown-menu"
					class="ui-menu"
					:align="align"
					:side-offset="5"
					:collision-padding="overlay.collisionPadding.value"
					@interact-outside="overlay.interactOutside"
					@close-auto-focus="overlay.closeAutoFocus"
				>
					<UiScrollArea>
						<template v-for="item in items" :key="item.id">
							<DropdownMenuSeparator v-if="item.separatorBefore" class="ui-menu__separator" />
							<DropdownMenuItem
								class="ui-menu__item"
								:data-tone="item.tone ?? 'neutral'"
								:disabled="item.disabled"
								@select="select(item.id)"
							>
								<component :is="item.icon" v-if="item.icon" :size="16" aria-hidden="true" />
								<span>{{ item.label }}</span>
							</DropdownMenuItem>
						</template>
					</UiScrollArea>
				</DropdownMenuContent></UiTransition
			>
		</DropdownMenuPortal>
	</DropdownMenuRoot>
</template>
