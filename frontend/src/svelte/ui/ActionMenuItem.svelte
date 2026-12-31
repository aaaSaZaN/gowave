<script lang="ts">
    import type { HTMLButtonAttributes } from 'svelte/elements'
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'

    let {
        icon,
        iconSize = 18,
        tabindex = -1,
        children,
        ...attrs
    }: HTMLButtonAttributes & { icon?: IconName; iconSize?: number } = $props()
</script>

<button {...attrs} type="button" role="menuitem" {tabindex}>
    {#if icon}
        <Icon name={icon} size={iconSize} />
    {/if}
    {@render children?.()}
</button>
