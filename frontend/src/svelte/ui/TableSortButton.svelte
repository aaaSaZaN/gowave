<script lang="ts">
    import Icon from './Icon.svelte'

    let {
        label,
        direction,
        onclick
    }: {
        label: string
        direction: 'ascending' | 'descending' | 'none'
        onclick: () => void
    } = $props()
</script>

<button class="mantine-UnstyledButton-root" type="button" {onclick}>
    <span>{label}</span>
    <span class={['indicator', { active: direction !== 'none' }]} aria-hidden="true">
        <Icon
            name={direction === 'ascending'
                ? 'TbArrowUp'
                : direction === 'descending'
                  ? 'TbArrowDown'
                  : 'TbArrowsSort'}
            size={14}
        />
    </span>
</button>

<style>
    button {
        display: flex;
        align-items: center;
        justify-content: space-between;
        width: 100%;
        gap: var(--mantine-spacing-xs);
        font-weight: inherit;
    }

    .indicator {
        display: inline-flex;
        color: var(--mantine-color-dimmed);
    }

    button:is(:hover, :focus-visible) .indicator,
    .indicator.active {
        color: var(--gw-accent);
    }
</style>
