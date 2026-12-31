<script lang="ts">
    import type { Snippet } from 'svelte'
    import type { IconName } from './icons'
    import ThemeIcon from './ThemeIcon.svelte'

    let {
        title,
        icon,
        tone = 'cyan',
        children
    }: { title: string; icon: IconName; tone?: string; children: Snippet } = $props()
</script>

<header class="table-title">
    <div class="table-heading">
        <ThemeIcon {icon} {tone} size={42} iconSize={24} />
        <h1>{title}</h1>
    </div>
    <div class="heading-actions">{@render children()}</div>
</header>

<style>
    .table-title,
    .table-heading,
    .heading-actions {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-md);
    }

    .table-title {
        justify-content: space-between;
        padding: var(--mantine-spacing-md);
    }

    .table-heading h1 {
        margin: 0;
        overflow-wrap: anywhere;
        font-size: var(--mantine-h4-font-size);
        font-weight: var(--mantine-h4-font-weight);
        line-height: var(--mantine-h4-line-height);
    }

    @media (max-width: 40em) {
        .table-title {
            flex-wrap: wrap;
            gap: 6px;
            padding: 8px;
        }

        .table-heading {
            min-width: 0;
            gap: 6px;
        }

        .table-heading h1 {
            font-size: var(--mantine-font-size-md);
        }

        .heading-actions {
            max-width: 100%;
            flex-wrap: wrap;
            gap: 4px;
            margin-inline-start: auto;
        }
    }
</style>
