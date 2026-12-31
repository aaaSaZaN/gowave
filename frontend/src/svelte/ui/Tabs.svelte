<script lang="ts" generics="Id extends string">
    import BrandIcon from './BrandIcon.svelte'
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'
    import SelectField from './SelectField.svelte'

    let {
        id,
        label,
        items,
        selected,
        variant = 'default',
        compact = false,
        disabled = false,
        onselect
    }: {
        id: string
        label: string
        items: readonly { id: Id; label: string; icon: IconName | 'Logo' }[]
        selected: Id
        variant?: 'default' | 'underline'
        compact?: boolean
        disabled?: boolean
        onselect: (id: Id) => void
    } = $props()

    function keydown(event: KeyboardEvent, index: number): void {
        const direction = document.documentElement.dir === 'rtl' ? -1 : 1
        const next = {
            ArrowLeft: (index - direction + items.length) % items.length,
            ArrowRight: (index + direction + items.length) % items.length,
            Home: 0,
            End: items.length - 1
        }[event.key]
        if (next === undefined || disabled) return
        const item = items[next]
        if (!item) return
        event.preventDefault()
        onselect(item.id)
        document.getElementById(`${id}-tab-${item.id}`)?.focus()
    }
</script>

{#if compact}
    <div class="section-picker">
        <SelectField
            {label}
            placeholder={label}
            value={selected}
            {disabled}
            options={items.map(({ id, label }) => ({ value: id, label }))}
            searchable={false}
            clearable={false}
            hideLabel
            size="md"
            onchoose={(value) => {
                const item = items.find(({ id }) => id === value)
                if (item) onselect(item.id)
            }}
        />
    </div>
{/if}
<div
    class={['tabs', { compact, underline: variant === 'underline' }]}
    role="tablist"
    aria-label={label}
>
    {#each items as item, index (item.id)}
        <button
            type="button"
            class="mantine-UnstyledButton-root"
            role="tab"
            id={`${id}-tab-${item.id}`}
            aria-controls={`${id}-panel-${item.id}`}
            aria-selected={item.id === selected}
            tabindex={item.id === selected ? 0 : -1}
            {disabled}
            onclick={() => onselect(item.id)}
            onkeydown={(event) => keydown(event, index)}
        >
            {#if item.icon === 'Logo'}
                <BrandIcon size={16} />
            {:else}
                <Icon name={item.icon} size={variant === 'underline' ? 16 : 19} />
            {/if}
            {item.label}
        </button>
    {/each}
</div>

<style>
    .tabs {
        display: flex;
        flex-wrap: wrap;
        gap: var(--mantine-spacing-xs);
        margin-block-end: var(--mantine-spacing-md);
    }

    button {
        display: inline-flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
        padding: var(--mantine-spacing-xs) var(--mantine-spacing-sm);
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
        color: var(--mantine-color-text);
        font-size: var(--mantine-font-size-sm);
        font-weight: 600;
    }

    .tabs.underline {
        display: grid;
        grid-auto-columns: minmax(0, 1fr);
        grid-auto-flow: column;
        gap: 0;
        margin-block-end: 0;
    }

    .underline button {
        justify-content: center;
        gap: 6px;
        min-width: 0;
        padding: var(--mantine-spacing-xs) 3px;
        border: 0;
        border-bottom: 2px solid var(--mantine-color-default-border);
        border-radius: 0;
        background: transparent;
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-xs);
        font-weight: 500;
        text-align: center;
        overflow-wrap: anywhere;
    }

    button:disabled {
        opacity: 0.6;
        cursor: not-allowed;
    }

    button:not(:disabled):hover {
        background: var(--mantine-color-default-hover);
    }

    button[aria-selected="true"] {
        color: var(--mantine-primary-color-light-color);
        background: var(--mantine-primary-color-light);
        border-color: color-mix(in srgb, var(--mantine-primary-color-6) 30%, transparent);
    }

    .underline button[aria-selected="true"] {
        border-color: var(--mantine-primary-color-filled);
        color: var(--mantine-color-bright);
        font-weight: 600;
    }

    .section-picker {
        display: none;
    }

    @media (max-width: 48em) {
        .tabs.compact {
            display: none;
        }

        .section-picker {
            display: block;
            margin-block-end: var(--mantine-spacing-md);
        }

        .section-picker :global(input) {
            min-height: 44px;
            font-size: 1rem;
        }
    }
</style>
