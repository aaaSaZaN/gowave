<script module lang="ts">
    export type RecordColumn<Row, Key extends string = string> = {
        key: Key
        label: string
        width: number
        filter?: (row: Row) => string
        sortValue: (row: Row) => Date | number | string | null | undefined
    }
</script>

<script lang="ts" generics="Row, Key extends string">
    import { fixedVirtualWindow } from '@shared/lib/virtual-layout'
    import { type Snippet, untrack } from 'svelte'
    import { locale } from '../i18n.svelte'
    import RouteLoading from '../RouteLoading.svelte'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import DataTable from '../ui/DataTable.svelte'
    import EmptyState from '../ui/EmptyState.svelte'
    import { reorderHandle } from '../ui/entity-order'
    import Icon from '../ui/Icon.svelte'
    import type { IconName } from '../ui/icons'
    import { notifications } from '../ui/notification-state.svelte'
    import TablePopup from '../ui/TablePopup.svelte'

    let {
        records,
        columns,
        rowKey,
        defaultSort,
        label,
        pending = false,
        rowHeight = 40,
        minColumnWidth = 90,
        emptyIcon = 'TbDatabaseOff',
        emptyText = 'No records',
        tieBreak,
        cell,
        rowAction,
        mobileHeader,
        mobileFields
    }: {
        records: readonly Row[]
        columns: readonly RecordColumn<Row, Key>[]
        rowKey: (row: Row) => string | number
        defaultSort: Key
        label: string
        pending?: boolean
        rowHeight?: number
        minColumnWidth?: number
        emptyIcon?: IconName
        emptyText?: string
        tieBreak?: (a: Row, b: Row) => number
        cell: Snippet<[Row, Key, (value: string) => void]>
        rowAction?: Snippet<[Row]>
        mobileHeader: Snippet<[Row, number]>
        mobileFields: Snippet<[Row]>
    } = $props()

    let t = $derived(locale.t)
    const id = $props.id()
    let order = $state<Key[]>(untrack(() => columns.map((column) => column.key)))
    let hidden = $state<Key[]>([])
    let widths = $state<Record<string, number>>({})
    let resize = $state<{ key: Key; start: number; width: number }>()
    let offset = $state(0)
    const maxTableHeight = 500
    const headerHeight = 38
    let sort = $state<Key>(untrack(() => defaultSort))
    let ascending = $state(false)
    let filters = $state<Record<string, string>>({})
    let popup = $state<{
        anchor: HTMLElement
        mode: 'reset' | 'columns' | 'filter'
        key?: Key
    }>()
    let collator = $derived(new Intl.Collator(locale.language, { numeric: true }))
    let byKey = $derived(
        new Map<Key, RecordColumn<Row, Key>>(columns.map((column) => [column.key, column]))
    )
    let visible = $derived(order.filter((key) => !hidden.includes(key)))
    let hasActiveFilters = $derived(Object.values(filters).some((term) => Boolean(term?.trim())))
    let actionWidth = $derived(rowAction ? 60 : 0)

    function columnWidth(key: Key): number {
        return widths[key] ?? byKey.get(key)?.width ?? 180
    }

    function columnLabel(key: Key): string {
        return byKey.get(key)?.label ?? key
    }

    const tableWidth = $derived(
        visible.reduce((total, key) => total + columnWidth(key), actionWidth)
    )

    function sortBy(key: Key): void {
        if (sort === key) ascending = !ascending
        else {
            sort = key
            ascending = true
        }
    }

    function reorder(key: Key, target: string): void {
        const source = order.indexOf(key)
        const destination = order.indexOf(target as Key)
        if (source === -1 || destination === -1 || source === destination) return
        order.splice(source, 1)
        order.splice(destination, 0, key)
    }

    function toggle(key: Key): void {
        if (hidden.includes(key)) hidden = hidden.filter((item) => item !== key)
        else if (visible.length > 1) hidden = [...hidden, key]
    }

    function copy(value: string): void {
        void navigator.clipboard.writeText(value).then(
            () =>
                notifications.show({
                    title: t('common.message.copied'),
                    message: value,
                    color: 'teal'
                }),
            (failure: unknown) =>
                notifications.show({
                    title: t('common.message.error'),
                    message: failure instanceof Error ? failure.message : t('common.message.error'),
                    color: 'red'
                })
        )
    }

    let rows = $derived.by(() => {
        const criteria = columns.flatMap((column) => {
            if (!column.filter) return []
            const term = (filters[column.key] ?? '').trim().toLocaleLowerCase(locale.language)
            return term ? [{ filter: column.filter, term }] : []
        })
        const sortColumn = byKey.get(sort)
        return records
            .filter((row) =>
                criteria.every(({ filter, term }) =>
                    filter(row).toLocaleLowerCase(locale.language).includes(term)
                )
            )
            .sort((a, b) => {
                let diff = 0
                if (sortColumn) {
                    const left = sortColumn.sortValue(a)
                    const right = sortColumn.sortValue(b)
                    diff =
                        left instanceof Date && right instanceof Date
                            ? left.getTime() - right.getTime()
                            : typeof left === 'number' && typeof right === 'number'
                              ? left - right
                              : collator.compare(String(left ?? ''), String(right ?? ''))
                }
                return (ascending ? diff : -diff) || (tieBreak?.(a, b) ?? 0)
            })
    })
    const virtual = $derived(
        fixedVirtualWindow(rows.length, rowHeight, offset, maxTableHeight - headerHeight)
    )
</script>

<div class="desktop">
    <div
        class="table-scroll"
        style:--row-height={`${rowHeight}px`}
        onscroll={(event) => (offset = event.currentTarget.scrollTop)}
    >
        <DataTable class="user-records-table" aria-label={label} style={`width: ${tableWidth}px`}>
            <colgroup>
                {#each visible as key (key)}
                    <col style:width={`${columnWidth(key)}px`}>
                {/each}
                {#if rowAction}
                    <col style:width="60px">
                {/if}
            </colgroup>
            <thead>
                <tr>
                    {#each visible as key (key)}
                        {const column = $derived(byKey.get(key))}
                        <th
                            scope="col"
                            aria-sort={sort === key
                                ? ascending
                                    ? 'ascending'
                                    : 'descending'
                                : 'none'}
                            data-reorder-key={key}
                        >
                            <div class="column">
                                <button
                                    type="button"
                                    class="mantine-UnstyledButton-root drag"
                                    aria-label={`Reorder ${columnLabel(key)}`}
                                    {@attach reorderHandle(() => ({
                                        axis: 'x',
                                        drop: (target) => reorder(key, target)
                                    }))}
                                    onkeydown={(event) => {
                                        if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight')
                                            return
                                        const target =
                                            visible[
                                                visible.indexOf(key) +
                                                    (event.key === 'ArrowLeft' ? -1 : 1)
                                            ]
                                        if (!target) return
                                        event.preventDefault()
                                        reorder(key, target)
                                    }}
                                >
                                    <Icon name="TbGripVertical" size={16} />
                                </button>
                                <button
                                    type="button"
                                    class="mantine-UnstyledButton-root heading"
                                    onclick={() => sortBy(key)}
                                >
                                    {columnLabel(key)}
                                </button>
                                {#if column?.filter && filters[key]}
                                    <ActionIcon
                                        icon="TbX"
                                        label={t('common.action.clear')}
                                        size={18}
                                        iconSize={14}
                                        subtle
                                        onclick={() => {
                                            filters[key] = ''
                                        }}
                                    />
                                {/if}
                                <ActionIcon
                                    icon={sort === key
                                        ? ascending
                                            ? 'TbSortAscending'
                                            : 'TbSortDescending'
                                        : 'TbArrowsSort'}
                                    label={t('get-hwid-user-devices.feature.sort-by')}
                                    size={18}
                                    iconSize={16}
                                    subtle
                                    onclick={() => sortBy(key)}
                                />
                                {#if column?.filter}
                                    <ActionIcon
                                        icon="TbFilter"
                                        label={t('common.action.search')}
                                        size={22}
                                        iconSize={16}
                                        {...filters[key] ? { tone: 'cyan' } : {}}
                                        onclick={(event) => {
                                            if (event.currentTarget instanceof HTMLElement)
                                                popup = {
                                                    anchor: event.currentTarget,
                                                    mode: 'filter',
                                                    key
                                                }
                                        }}
                                    />
                                {/if}
                                <button
                                    class="mantine-UnstyledButton-root resize"
                                    type="button"
                                    aria-label={`Resize ${columnLabel(key)}`}
                                    onpointerdown={(event) => {
                                        if (event.button !== 0) return
                                        resize = {
                                            key,
                                            start: event.clientX,
                                            width: columnWidth(key)
                                        }
                                        event.currentTarget.setPointerCapture(event.pointerId)
                                    }}
                                    onpointermove={(event) => {
                                        if (!resize || resize.key !== key) return
                                        const direction = locale.direction === 'rtl' ? -1 : 1
                                        widths[key] = Math.max(
                                            minColumnWidth,
                                            resize.width +
                                                (event.clientX - resize.start) * direction
                                        )
                                    }}
                                    onlostpointercapture={() => (resize = undefined)}
                                    onkeydown={(event) => {
                                        if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight')
                                            return
                                        event.preventDefault()
                                        widths[key] = Math.max(
                                            minColumnWidth,
                                            columnWidth(key) + (event.key === 'ArrowLeft' ? -8 : 8)
                                        )
                                    }}
                                ></button>
                            </div>
                        </th>
                    {/each}
                    {#if rowAction}
                        <th aria-label={t('common.action.actions')} scope="col"></th>
                    {/if}
                </tr>
            </thead>
            <tbody>
                {#if virtual.from > 0}
                    <tr aria-hidden="true" class="spacer">
                        <td
                            colspan={visible.length + (rowAction ? 1 : 0)}
                            style:height={`${virtual.from * rowHeight}px`}
                        ></td>
                    </tr>
                {/if}
                {#each rows.slice(virtual.from, virtual.to) as row (rowKey(row))}
                    <tr>
                        {#each visible as key (key)}
                            <td>{@render cell(row, key, copy)}</td>
                        {/each}
                        {#if rowAction}
                            <td class="action-cell">{@render rowAction(row)}</td>
                        {/if}
                    </tr>
                {/each}
                {#if virtual.to < rows.length}
                    <tr aria-hidden="true" class="spacer">
                        <td
                            colspan={visible.length + (rowAction ? 1 : 0)}
                            style:height={`${(rows.length - virtual.to) * rowHeight}px`}
                        ></td>
                    </tr>
                {/if}
            </tbody>
        </DataTable>
        {#if !rows.length}
            <div class="table-empty">
                {#if pending}
                    <RouteLoading compact />
                {:else}
                    <span class="empty-icon"><Icon name={emptyIcon} size={24} /></span>
                    {emptyText}
                {/if}
            </div>
        {/if}
    </div>
    <div class="footer">
        <Button
            icon="TbRestore"
            variant="default"
            onclick={(event) => (popup = { anchor: event.currentTarget, mode: 'reset' })}
        >
            {t('common.action.reset')} <Icon name="TbChevronDown" size={16} />
        </Button>
        <Button
            icon="TbColumns3"
            variant="default"
            onclick={(event) => (popup = { anchor: event.currentTarget, mode: 'columns' })}
        >
            {visible.length}/{columns.length}
        </Button>
    </div>
</div>
<div class="mobile">
    {#if pending}
        <RouteLoading compact />
    {:else if !records.length}
        <EmptyState icon="TbDevices" label={t('common.message.nothing-found')} />
    {:else}
        {#each records as row, index (rowKey(row))}
            <section class="mobile-card">
                <header class="mobile-card-header">
                    {@render mobileHeader(row, index)}
                </header>
                <hr class="card-divider">
                <div class="mobile-fields">
                    {@render mobileFields(row)}
                </div>
            </section>
        {/each}
    {/if}
</div>

{#if popup}
    <TablePopup
        anchor={popup.anchor}
        id={`${id}-options`}
        label={popup.key ? columnLabel(popup.key) : t('common.action.actions')}
        role="dialog"
        alignEnd
        width={240}
        preferAbove={popup.mode !== 'filter'}
        focusOnOpen
        close={() => (popup = undefined)}
    >
        {#if popup.mode === 'filter' && popup.key}
            {const key = $derived(popup.key)}
            <input
                class="gw-input filter"
                type="search"
                data-popup-autofocus
                aria-label={columnLabel(key)}
                placeholder="Filter by..."
                value={filters[key] ?? ''}
                oninput={(event) => (filters[key] = event.currentTarget.value)}
            >
        {:else if popup.mode === 'columns'}
            <div class="column-actions">
                <Button
                    variant="subtle"
                    icon="TbEye"
                    disabled={hidden.length === 0}
                    onclick={() => (hidden = [])}
                    >{t('columns-visibility-popover.show-all')}</Button
                >
                <Button
                    variant="subtle"
                    icon="TbEyeOff"
                    disabled={visible.length <= 1}
                    onclick={() => (hidden = order.slice(1))}
                    >{t('columns-visibility-popover.hide-all')}</Button
                >
            </div>
            <div class="column-options">
                {#each columns as column (column.key)}
                    <label
                        ><input
                            type="checkbox"
                            checked={!hidden.includes(column.key)}
                            disabled={visible.length === 1 && visible.includes(column.key)}
                            onchange={() => toggle(column.key)}
                        >{column.label}</label
                    >
                {/each}
            </div>
        {:else}
            <div class="reset-options">
                <Button
                    variant="subtle"
                    icon="TbRestore"
                    onclick={() => {
                        sort = defaultSort
                        ascending = false
                        popup = undefined
                    }}
                    >{t('hosts-datatable.widget.reset-sort')}</Button
                >
                <Button
                    variant="subtle"
                    icon="TbRestore"
                    onclick={() => {
                        widths = {}
                        popup = undefined
                    }}
                    >{t('nodes-datatable.widget.column-width')}</Button
                >
                <Button
                    variant="subtle"
                    icon="TbRestore"
                    onclick={() => {
                        order = columns.map((column) => column.key)
                        popup = undefined
                    }}
                    >{t('nodes-datatable.widget.column-order')}</Button
                >
                <Button
                    variant="subtle"
                    icon="TbRestore"
                    onclick={() => {
                        hidden = []
                        popup = undefined
                    }}
                    >{t('nodes-datatable.widget.column-toggle')}</Button
                >
                {#if hasActiveFilters}
                    <Button
                        variant="subtle"
                        icon="TbX"
                        onclick={() => {
                            filters = {}
                            popup = undefined
                        }}
                        >{t('action-group.feature.clear-filters')}</Button
                    >
                {/if}
            </div>
        {/if}
    </TablePopup>
{/if}

<style>
    .desktop {
        display: grid;
        gap: var(--mantine-spacing-md);
        min-width: 0;
    }
    .footer {
        display: flex;
        align-items: center;
        justify-content: end;
        gap: var(--mantine-spacing-xs);
    }
    .table-scroll {
        position: relative;
        max-height: 500px;
        max-width: 100%;
        overflow: auto;
        border: 1px solid var(--mantine-color-default-border);
        border-radius: var(--mantine-radius-sm);
    }
    :global(.user-records-table) {
        min-width: 100%;
        border-collapse: separate;
        background: var(--gw-card-base, transparent);
        border-spacing: 0;
        table-layout: fixed;
        font-size: var(--mantine-font-size-sm);
    }
    :is(th, td) {
        padding-inline: var(--mantine-spacing-sm);
        border-block-end: 1px solid var(--mantine-color-default-border);
        border-inline-end: 1px solid var(--mantine-color-default-border);
        text-align: start;
    }
    th {
        height: 38px;
        position: sticky;
        top: 0;
        z-index: 1;
        background: var(--gw-card-base, var(--mantine-color-body));
    }
    td {
        height: var(--row-height);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }
    td.action-cell {
        text-align: center;
    }
    :is(th, td):last-child {
        border-inline-end: 0;
    }
    th:first-child,
    td:first-child {
        position: sticky;
        inset-inline-start: 0;
        background: var(--gw-card-base, var(--mantine-color-body));
        box-shadow: 1px 0 var(--mantine-color-default-border);
    }
    th:first-child {
        z-index: 2;
    }
    th:global([data-reorder-active]) {
        z-index: 3;
    }
    .column {
        display: flex;
        align-items: center;
        gap: 4px;
        white-space: nowrap;
        min-width: 0;
    }
    .drag {
        color: var(--mantine-color-cyan-4);
    }
    .resize {
        position: absolute;
        inset: 0 0 0 auto;
        width: 6px;
        cursor: col-resize;
        touch-action: none;
    }
    .resize:hover {
        background: var(--mantine-color-cyan-light);
    }
    .heading {
        flex: 1;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        text-align: start;
        font-weight: 700;
    }
    tr:nth-child(even) td {
        background: var(--gw-raised-bg);
    }
    tr:hover td {
        background: var(--mantine-color-default-hover);
    }
    td:global([data-reorder-moving]) {
        background: var(--gw-card-base, var(--mantine-color-body));
    }
    .spacer td:first-child {
        position: static;
        padding: 0;
        border: 0;
        box-shadow: none;
    }
    td :global(a),
    td :global(time),
    td :global(.cell-copy) {
        font-family: var(--mantine-font-family-monospace);
    }
    td :global(.cell-copy) {
        display: block;
        max-width: 100%;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }
    td :global(.cell-copy:hover) {
        color: var(--gw-accent);
    }
    .table-empty {
        position: sticky;
        inset-inline-start: 0;
        width: 100%;
        height: 260px;
        display: grid;
        place-content: center;
        justify-items: center;
        gap: 6px;
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-sm);
        pointer-events: none;
    }
    .empty-icon {
        display: grid;
        width: 44px;
        height: 44px;
        place-items: center;
        border-radius: 50%;
        background: var(--mantine-color-gray-light);
        color: var(--mantine-color-dimmed);
    }
    .filter {
        width: 100%;
    }
    .column-actions {
        display: grid;
        grid-template-columns: repeat(2, minmax(0, 1fr));
        gap: 4px;
        margin-block-end: 8px;
        padding-block-end: 8px;
        border-block-end: 1px solid var(--mantine-color-default-border);
    }
    .column-options,
    .reset-options {
        display: grid;
        gap: 6px;
    }
    .column-options label {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 4px;
    }
    .reset-options :global(.mantine-Button-root) {
        justify-content: flex-start;
    }
    .mobile {
        display: none;
    }
    .mobile-card {
        display: grid;
        gap: var(--mantine-spacing-sm);
        padding: var(--mantine-spacing-md);
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
    }
    .mobile-card-header {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-sm);
    }
    .mobile-card-header :global(strong) {
        flex: 1;
        color: var(--mantine-color-bright);
        font-size: var(--mantine-font-size-md);
    }
    .card-divider {
        margin: 0;
        border: 0;
        border-block-start: 1px solid var(--mantine-color-default-border);
    }
    .mobile-fields {
        display: grid;
        gap: var(--mantine-spacing-xs);
    }
    .mobile-fields :global(.mobile-ip-row) {
        display: flex;
        align-items: flex-end;
        gap: var(--mantine-spacing-xs);
    }
    @media (max-width: 64rem) {
        .desktop {
            display: none;
        }
        .mobile {
            display: grid;
            gap: var(--mantine-spacing-md);
        }
    }
</style>
