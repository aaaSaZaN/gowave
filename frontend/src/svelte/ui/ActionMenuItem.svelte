<script lang="ts">
    import type { HTMLButtonAttributes } from 'svelte/elements'
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'

    let { icon, children, ...attrs }: HTMLButtonAttributes & { icon?: IconName } = $props()
</script>

<button {...attrs} type="button" role="menuitem" tabindex="-1">
    {#if icon}
        <Icon name={icon} size={18} />
    {/if}
    {@render children?.()}
</button>
