<script lang="ts">
    import type { Snippet } from 'svelte'
    import { locale } from '../i18n.svelte'
    import ActionIcon from './ActionIcon.svelte'
    import ActionMenu from './ActionMenu.svelte'

    let { count, clear, children }: { count: number; clear: () => void; children: Snippet } =
        $props()
</script>

<div class="selection-toolbar">
    <span role="status">{locale.t('common.message.selected', { count })}</span>
    <ActionMenu label={locale.t('common.action.bulk-actions')} size={44} hover={false} width={280}>
        {@render children()}
    </ActionMenu>
    <ActionIcon
        icon="TbX"
        label={locale.t('common.action.clear-selection')}
        size={44}
        subtle
        onclick={clear}
    />
</div>

<style>
    .selection-toolbar {
        display: flex;
        align-items: center;
        gap: 4px;
        padding-inline: 8px;
        border: 1px solid var(--gw-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
    }

    span {
        flex: 1;
        overflow-wrap: anywhere;
    }
</style>
