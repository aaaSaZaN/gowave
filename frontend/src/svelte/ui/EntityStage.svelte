<script lang="ts">
    import type { IconName } from './icons'
    import ThemeIcon from './ThemeIcon.svelte'

    let { id, title, icon }: { id?: string; title: string; icon: IconName } = $props()
</script>

<main class="stage">
    <div class="stage-card">
        <ThemeIcon {icon} tone="gray" rounded size={64} iconSize={32} />
        <div>
            <p>{title}</p>
            {#if id}
                <code>{id}</code>
            {/if}
        </div>
    </div>
</main>

<style>
    .stage {
        display: grid;
        place-items: center;
        min-height: calc(100dvh - var(--header-height, 116px) - 48px);
    }
    .stage-card {
        display: grid;
        justify-items: center;
        gap: var(--mantine-spacing-lg);
        max-width: 90vw;
        min-width: min(320px, 90vw);
        padding: var(--mantine-spacing-xl);
        border: 1px solid var(--mantine-color-default-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-card-bg);
        text-align: center;
    }
    p {
        margin: 0 0 var(--mantine-spacing-xs);
        color: var(--mantine-color-dimmed);
        font-weight: 600;
    }
    code {
        padding: 2px 4px;
        border-radius: var(--mantine-radius-sm);
        background: var(--mantine-color-dark-5);
        font-family: var(--mantine-font-family-monospace);
        font-size: var(--mantine-font-size-xs);
        overflow-wrap: anywhere;
    }
</style>
