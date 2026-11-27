<script setup lang="ts">
// .dp-btn of the design system. One primary action per screen (primary, Signal); the rest are
// secondary, ghost or danger. A router link renders as an <a> with the same classes.
import { computed, toRef, type Ref } from 'vue'
import { useLink, type RouteLocationRaw } from 'vue-router'

const props = withDefaults(
  defineProps<{
    variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
    size?: 'sm' | 'md' | 'lg'
    /** A square, icon-only button: give it an aria-label. */
    icon?: boolean
    block?: boolean
    /** Working: shows the spinner and refuses clicks, so a second press cannot send a second request. */
    loading?: boolean
    disabled?: boolean
    /** With disabled: stay focusable and say why, instead of the native disabled attribute (which can't take focus or a tip). */
    tip?: string
    /** Renders a link to this route instead of a <button>. */
    to?: RouteLocationRaw
    type?: 'button' | 'submit' | 'reset'
  }>(),
  { variant: 'secondary', size: 'md', type: 'button' },
)
const emit = defineEmits<{ click: [event: MouseEvent] }>()

// useLink needs the router, so it is only asked for when the button is a link.
const link = props.to !== undefined ? useLink({ to: toRef(props, 'to') as Ref<RouteLocationRaw> }) : null

const blocked = computed(() => !!props.loading || !!props.disabled)
// A button with a tip must stay focusable, so it gets aria-disabled; a plain disabled one gets the real attribute.
const soft = computed(() => !!props.disabled && !props.loading && !!props.tip)
const asLink = computed(() => link !== null)

const classes = computed(() => [
  'dp-btn',
  `dp-btn--${props.variant}`,
  props.size !== 'md' && `dp-btn--${props.size}`,
  props.icon && 'dp-btn--icon',
  props.block && 'dp-btn--block',
])

function onClick(event: MouseEvent) {
  if (blocked.value) {
    event.preventDefault()
    return
  }
  emit('click', event)
  link?.navigate(event)
}
</script>

<template>
  <component
    :is="asLink ? 'a' : 'button'"
    :class="classes"
    :type="asLink ? undefined : type"
    :href="asLink && !blocked ? link?.href.value : undefined"
    :disabled="!asLink && blocked && !soft ? true : undefined"
    :aria-disabled="blocked && (asLink || soft) ? 'true' : undefined"
    :aria-busy="loading ? 'true' : undefined"
    :data-dp-tip="soft ? tip : undefined"
    @click="onClick"
  >
    <span v-if="loading" class="dp-spinner" aria-hidden="true"><i></i><i></i><i></i></span>
    <slot />
  </component>
</template>
