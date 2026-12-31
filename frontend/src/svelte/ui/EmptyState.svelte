<script lang="ts">
    import type { Snippet } from 'svelte'
    import type { IconName } from './icons'
    import ThemeIcon from './ThemeIcon.svelte'

    let {
        icon,
        iconSize,
        label,
        variant = 'panel',
        description,
        actions
    }: {
        icon: IconName
        iconSize?: number
        label: string
        variant?: 'panel' | 'embedded' | 'compact'
        description?: string | undefined
        actions?: Snippet
    } = $props()
</script>

<div class={['empty', variant]}>
    <ThemeIcon
        {icon}
        tone="gray"
        rounded
        size={variant === 'compact' ? 44 : 64}
        iconSize={iconSize ?? (variant === 'compact' ? 24 : 32)}
    />
    <div>
        {#if variant === 'compact'}
            <span>{label}</span>
        {:else}
            <h2>{label}</h2>
        {/if}
        {#if description}
            <p>{description}</p>
        {/if}
    </div>
    {@render actions?.()}
</div>

<style>
    .empty {
        display: flex;
        flex-direction: column;
        align-items: center;
        justify-content: center;
        gap: var(--mantine-spacing-lg);
        padding: 64px var(--mantine-spacing-xl);
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
        text-align: center;
        overflow-wrap: anywhere;
    }

    .empty.embedded,
    .empty.compact {
        padding: var(--mantine-spacing-xl) 0;
        border: 0;
        background: transparent;
    }

    .empty.compact {
        flex: 1;
        gap: var(--mantine-spacing-xs);
        padding: var(--mantine-spacing-md);
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-sm);
    }

    p {
        margin: var(--mantine-spacing-xs) 0 0;
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-sm);
        line-height: var(--mantine-line-height-sm);
        white-space: pre-line;
    }
    h2 {
        margin: 0;
        font-size: var(--mantine-h4-font-size);
        font-weight: var(--mantine-h4-font-weight);
        line-height: var(--mantine-line-height-lg);
    }

    @media (max-width: 48em) {
        .empty {
            gap: 8px;
            padding: 24px 12px;
        }

        h2 {
            font-size: var(--mantine-font-size-md);
        }
    }
</style>
