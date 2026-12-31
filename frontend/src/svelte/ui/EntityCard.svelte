<script lang="ts">
    import ColorHash from '@shared/lib/color'
    import type { ComponentProps, Snippet } from 'svelte'
    import { locale } from '../i18n.svelte'
    import ActionMenu from './ActionMenu.svelte'
    import EntityCount from './EntityCount.svelte'
    import { reorderHandle } from './entity-order'
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'

    let {
        name,
        icon,
        active,
        highlight = active,
        tags = [],
        metadata = [],
        badges = [],
        compact = false,
        href,
        open,
        actions,
        label,
        reorder
    }: {
        name: string
        icon: IconName
        active: boolean
        highlight?: boolean
        tags?: readonly string[]
        metadata?: readonly string[]
        badges?: readonly ComponentProps<typeof EntityCount>[]
        compact?: boolean
        href?: string
        open?: (() => void) | undefined
        actions: Snippet
        label: string
        reorder?:
            | {
                  key: string
                  drop: (target: string) => void
              }
            | undefined
    } = $props()
    const tooltip = $derived([name, ...metadata, ...tags].filter(Boolean).join('\n'))
    const colorHash = new ColorHash({ lightness: [0.65, 0.65, 0.65] })
</script>

<li
    class={['entity-card', { active, compact, highlighted: highlight }]}
    data-reorder-key={reorder?.key}
>
    <span class="card-rail"></span>
    <span class="card-icon"><Icon name={icon} size={22} /></span>
    <div class="card-content">
        <div class="card-identity">
            <h2 class="card-title">
                {#if href}
                    <a {href} title={tooltip}>{name}</a>
                {:else}
                    <button
                        class="mantine-UnstyledButton-root"
                        type="button"
                        title={tooltip}
                        disabled={!open}
                        onclick={open}
                    >
                        {name}
                    </button>
                {/if}
            </h2>
            {#each metadata as text}
                {#if text}
                    <span class="card-metadata" title={text}>{text}</span>
                {/if}
            {/each}
            {#if tags.length}
                <span class="card-tags">
                    {#each tags as tag (tag)}
                        <span style:color={colorHash.hex(tag)}
                            ><Icon name="TbStar" size={12} />{tag}</span
                        >
                    {/each}
                </span>
            {/if}
        </div>
        <div class="card-badges">
            {#each badges as badge (badge.label)}
                <EntityCount {...badge} />
            {/each}
        </div>
    </div>
    <span class="card-actions">
        <ActionMenu {label} size={compact ? 28 : 30} width={compact ? 220 : 200}>
            {@render actions()}
        </ActionMenu>
        {#if reorder}
            <button
                type="button"
                class="mantine-UnstyledButton-root grip"
                aria-label={locale.t('common.action.reorder', { name })}
                title={locale.t('common.action.drag-to-reorder')}
                {@attach reorderHandle(() => ({ axis: 'grid', drop: reorder.drop }))}
            >
                <Icon name={compact ? 'TbGripVertical' : 'RiDraggable'} size={16} />
            </button>
        {/if}
    </span>
</li>

<style>
    .entity-card {
        position: relative;
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
        min-width: 0;
        min-height: 46px;
        padding: 6px 10px 6px 12px;
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-card-bg);
        cursor: pointer;
    }
    .entity-card:hover {
        background-color: var(--mantine-color-gray-outline-hover);
    }
    .card-rail {
        position: absolute;
        inset-block: 8px;
        inset-inline-start: 0;
        width: 2px;
        border-radius: 0 2px 2px 0;
        background: var(--mantine-color-dark-4);
    }
    .active .card-rail {
        background: var(--mantine-color-cyan-5);
    }
    .card-icon {
        display: grid;
        place-items: center;
        flex: none;
        width: 32px;
        height: 32px;
        border-radius: var(--mantine-radius-md);
        border: 1px solid var(--gw-gray-border);
        background: var(--gw-gray-gradient);
    }
    .highlighted .card-icon {
        border-color: var(--gw-teal-border);
        background: var(--gw-teal-gradient);
        color: var(--mantine-color-teal-4);
    }
    .card-content,
    .card-identity,
    .card-badges,
    .card-tags,
    .card-tags > span {
        display: flex;
        align-items: center;
    }
    .card-content {
        flex: 1;
        min-width: 0;
        flex-wrap: wrap;
        gap: 5px var(--mantine-spacing-xs);
    }
    .card-identity {
        flex: 1 0 min(6rem, 100%);
        gap: var(--mantine-spacing-xs);
        min-width: 0;
    }
    .card-metadata {
        min-width: 0;
        max-width: 45%;
        overflow: hidden;
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-xs);
        text-overflow: ellipsis;
        white-space: nowrap;
    }
    .card-tags {
        flex: 0 1 auto;
        max-width: 220px;
        overflow: hidden;
    }
    .card-tags > span {
        gap: 5px;
        padding-inline: 6px;
        font-size: var(--mantine-font-size-xs);
        font-weight: 700;
    }
    .card-badges {
        flex: none;
        flex-wrap: wrap;
        max-width: 100%;
        gap: var(--mantine-spacing-xs);
    }
    .entity-card:not(.compact) {
        --count-gap: 5px;
        --count-tint: 15%;
        --count-blue: var(--mantine-color-blue-4);
        --count-teal: var(--mantine-color-teal-4);
    }
    .card-title {
        flex: 1 0 min(45%, 8rem);
        min-width: 0;
        margin: 0;
        color: var(--mantine-color-bright);
        font: 700 var(--mantine-font-size-md) / 22px var(--mantine-font-family-monospace);
    }
    .card-title :is(a, button) {
        display: block;
        overflow: hidden;
        max-width: 100%;
        color: inherit;
        font: inherit;
        white-space: nowrap;
        text-decoration: none;
        text-overflow: ellipsis;
    }
    .card-title :is(a, button)::after {
        position: absolute;
        inset: 0;
        content: "";
    }
    .compact .card-badges,
    .card-actions {
        position: relative;
        z-index: 1;
    }
    .compact .card-badges {
        cursor: default;
    }
    .card-actions {
        display: inline-flex;
        flex: none;
        gap: var(--mantine-spacing-xs);
    }
    .compact .card-actions {
        /* Align actions across lists with and without a drag handle. */
        min-width: 50px;
        gap: 6px;
    }
    .grip {
        flex: none;
        display: grid;
        place-items: center;
        width: 18px;
        height: 30px;
        color: var(--mantine-color-gray-light-color);
    }
    .compact .grip {
        width: 16px;
        height: 28px;
        color: var(--mantine-color-text);
    }
    .grip:hover {
        background: var(--mantine-color-gray-light-hover);
    }
    @media (max-width: 48em) {
        .card-identity {
            display: contents;
        }
        .card-title {
            flex: 1 0 100%;
        }
        .card-metadata {
            max-width: 100%;
        }
        .card-tags {
            max-width: 100%;
            order: 3;
        }
    }
</style>
