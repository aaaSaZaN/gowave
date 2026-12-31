<script lang="ts">
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'
    import ThemeIcon from './ThemeIcon.svelte'

    let {
        icon,
        tone,
        label,
        description,
        disabled = false,
        onclick
    }: {
        icon: IconName
        tone?: string
        label: string
        description: string
        disabled?: boolean
        onclick: (event: MouseEvent) => void
    } = $props()
</script>

<button type="button" {disabled} {onclick}>
    {#if tone}
        <ThemeIcon {icon} {tone} />
    {:else}
        <Icon name={icon} size={22} />
    {/if}
    <span>
        <strong>{label}</strong>
        <small>{description}</small>
    </span>
</button>

<style>
    button {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-sm);
        padding: var(--mantine-spacing-sm);
        text-align: start;
        border: 1px solid var(--gw-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
        color: var(--mantine-color-text);
    }
    button:disabled {
        opacity: 0.5;
    }
    button:hover:not(:disabled) {
        background: var(--mantine-color-default-hover);
    }
    strong,
    small {
        display: block;
        overflow-wrap: anywhere;
    }
    small {
        color: var(--mantine-color-dimmed);
    }
</style>
