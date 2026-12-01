<script lang="ts">
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'

    let {
        label,
        icon,
        height,
        iconSize = 46
    }: { label: string; icon?: IconName; height: number; iconSize?: number } = $props()
</script>
<div class="placeholder" style:--placeholder-height={`${height}px`}>
    {#if icon}
        <Icon name={icon} size={iconSize} />
    {/if}
    <span>{label}</span>
</div>
<style>
    .placeholder {
        display: flex;
        min-height: var(--placeholder-height);
        flex-direction: column;
        align-items: center;
        justify-content: center;
        gap: var(--mantine-spacing-sm);
        font-size: var(--mantine-font-size-sm);
        color: var(--mantine-color-dimmed);
    }

    @media (max-width: 48em) {
        .placeholder {
            min-height: min(var(--placeholder-height), 112px);
            gap: 6px;
            text-align: center;
        }

        .placeholder :global(svg) {
            max-width: 24px;
            max-height: 24px;
        }
    }
</style>
