<script lang="ts">
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'

    let {
        icon,
        label,
        value,
        tone,
        onclick,
        showLabel = false
    }: {
        icon: IconName
        label: string
        value: number | string
        tone: 'blue' | 'teal' | 'gray'
        onclick?: () => void
        showLabel?: boolean
    } = $props()
    const text = $derived(value.toLocaleString('en-US'))
</script>

{#if onclick}
    <button
        type="button"
        class={['count mantine-UnstyledButton-root', tone]}
        title={label}
        aria-label={`${label} (${text})`}
        {onclick}
    >
        <Icon name={icon} size={12} />{text}
    </button>
{:else}
    <span class={['count', tone]} title={label}>
        <Icon name={icon} size={12} />
        <span class={{ 'sr-only': !showLabel }}>{label}</span>
        <data {value}>{text}</data>
    </span>
{/if}

<style>
    .count {
        --base: var(--mantine-color-gray-6);
        display: inline-flex;
        align-items: center;
        min-height: 26px;
        gap: var(--count-gap, 6px);
        padding-inline: var(--mantine-spacing-sm);
        border-radius: var(--mantine-radius-md);
        border: 1px solid color-mix(in srgb, var(--base) 30%, transparent);
        background: color-mix(in srgb, var(--base) var(--count-tint, 10%), transparent);
        color: var(--mantine-color-text);
        font-size: var(--mantine-font-size-xs);
        font-weight: 700;
    }
    .blue {
        --base: var(--mantine-color-blue-6);
        color: var(
            --count-blue,
            light-dark(var(--mantine-color-blue-8), var(--mantine-color-blue-4))
        );
    }
    .teal {
        --base: var(--mantine-color-teal-6);
        color: var(
            --count-teal,
            light-dark(var(--mantine-color-teal-8), var(--mantine-color-teal-4))
        );
    }
    .gray {
        background: color-mix(in srgb, var(--base) var(--count-tint, 8%), transparent);
    }
    button:hover {
        background: color-mix(in srgb, var(--base) 18%, transparent);
    }
</style>
