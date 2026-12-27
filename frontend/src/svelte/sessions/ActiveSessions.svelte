<script lang="ts">
    import { onMount } from 'svelte'
    import { locale } from '../i18n.svelte'
    import { flag } from '../nodes/analytics'
    import { p } from '../router'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import { useConfirmation } from '../ui/confirmation'
    import EmptyState from '../ui/EmptyState.svelte'
    import FormCard from '../ui/FormCard.svelte'
    import Icon from '../ui/Icon.svelte'
    import type { IconName } from '../ui/icons'
    import { notifications } from '../ui/notification-state.svelte'
    import Overlay from '../ui/Overlay.svelte'
    import ThemeIcon from '../ui/ThemeIcon.svelte'
    import Tooltip from '../ui/Tooltip.svelte'
    import {
        dropUserSessions,
        loadNodeSessions,
        loadUserSessions,
        type SessionDrop,
        type UserSessionNode,
        type UserSessionProgress
    } from './queries'
    import SessionIps from './SessionIps.svelte'
    import SessionScanProgress from './SessionScanProgress.svelte'
    import { sessionActivityCounts } from './scan'

    const confirmAction = useConfirmation()

    type Target = { name: string } & ({ kind: 'node'; uuid: string } | { kind: 'user'; id: number })
    type NodeUser = Awaited<ReturnType<typeof loadNodeSessions>>[number]
    type SortMode = 'default' | 'asc' | 'desc'

    let { target, close }: { target: Target; close: () => void } = $props()
    let controller: AbortController | undefined
    let t = $derived(locale.t)
    let loading = $state(true)
    let sending = $state(false)
    let error = $state('')
    let actionError = $state('')
    let progress = $state<UserSessionProgress>()
    let nodes = $state.raw<UserSessionNode[]>([])
    let users = $state.raw<NodeUser[]>([])
    let sort = $state<SortMode>('default')
    let requirements = $state(false)
    let page = $state(0)
    const pageSize = 24
    let sortedUsers = $derived(
        sort === 'default'
            ? users
            : [...users].sort((a, b) =>
                  sort === 'asc' ? a.ips.length - b.ips.length : b.ips.length - a.ips.length
              )
    )
    let totalPages = $derived(Math.max(1, Math.ceil(sortedUsers.length / pageSize)))
    let ips = $derived((target.kind === 'user' ? nodes : users).flatMap((entry) => entry.ips))
    let distinctIps = $derived(new Set(ips.map(({ ip }) => ip)).size)
    let now = $state(Date.now())
    let counts = $derived(sessionActivityCounts(ips, now))
    let format = $derived(new Intl.NumberFormat(locale.language))
    let minuteUnit = $derived(
        new Intl.NumberFormat(locale.language, {
            style: 'unit',
            unit: 'minute',
            unitDisplay: 'short'
        })
    )
    let hourUnit = $derived(
        new Intl.NumberFormat(locale.language, {
            style: 'unit',
            unit: 'hour',
            unitDisplay: 'short'
        })
    )
    let activityLabels = $derived({
        recent: `≤ ${minuteUnit.format(5)}`,
        idle: `${format.format(5)}–${minuteUnit.format(60)}`,
        stale: `> ${hourUnit.format(1)}`
    })
    let sortOptions = $derived<readonly { value: SortMode; label: string; icon: IconName }[]>([
        { value: 'default', label: t('common.action.default'), icon: 'TbSortAscending' },
        { value: 'asc', label: 'IP', icon: 'TbSortAscending' },
        { value: 'desc', label: 'IP', icon: 'TbSortDescending' }
    ])

    onMount(() => {
        void refresh()
        const clock = window.setInterval(() => (now = Date.now()), 30_000)
        return () => {
            window.clearInterval(clock)
            controller?.abort()
        }
    })

    async function refresh(): Promise<void> {
        controller?.abort()
        const request = new AbortController()
        controller = request
        const started = performance.now()
        const { signal } = request
        loading = true
        error = ''
        progress = undefined
        page = 0
        users = []
        nodes = []
        try {
            if (target.kind === 'node') {
                const result = await loadNodeSessions(target, signal)
                if (!signal.aborted) users = result
            } else {
                const result = await loadUserSessions(target.id, signal, (value) => {
                    progress = value
                })
                if (!signal.aborted) nodes = result
            }
        } catch (failure) {
            if (!signal.aborted) error = text(failure)
        } finally {
            const remaining = 450 - (performance.now() - started)
            if (!signal.aborted && remaining > 0)
                await new Promise<void>((resolve) => setTimeout(resolve, remaining))
            if (controller === request && !signal.aborted) {
                controller = undefined
                loading = false
            }
        }
    }

    function text(failure: unknown): string {
        return failure instanceof Error ? failure.message : t('common.message.error')
    }

    function dropLabel(selection: SessionDrop): string {
        switch (selection.kind) {
            case 'all':
                return t('user-active-session-drawer.widget.drop-all-user-connections-all-nodes')
            case 'node':
                return t('user-active-session-drawer.widget.drop-all-user-connections-this-node')
            case 'ip':
                return t('user-active-session-drawer.widget.drop-this-connection-on-this-node')
        }
    }

    async function drop(selection: SessionDrop, detail: string): Promise<void> {
        if (target.kind !== 'user' || sending || loading) return
        if (!(await confirmAction(`${dropLabel(selection)} — ${detail}`))) return
        sending = true
        actionError = ''
        try {
            await dropUserSessions(target.id, selection)
            notifications.show({
                title: t('common.message.success'),
                message: t('common.message.event-sent'),
                color: 'teal'
            })
        } catch (failure) {
            actionError = text(failure)
        } finally {
            sending = false
        }
    }

    function notifyCopied(ip: string): void {
        actionError = ''
        notifications.show({
            title: t('common.message.copied'),
            message: ip,
            color: 'teal'
        })
    }
</script>

{#snippet summaryStats()}
    {#if target.kind === 'user' && distinctIps > 0}
        <div class="distinct-row">
            <ThemeIcon icon="TbAlertTriangle" tone="yellow" size={34} iconSize={20} />
            <div class="distinct-text">
                <strong>{format.format(distinctIps)}</strong>
                <span>{t('active-sessions-drawer.widget.distinct-ips')}</span>
            </div>
        </div>
    {/if}
    <ul class="ip-stats">
        <li>
            <Tooltip text={activityLabels.recent} block>
                <div class="stat-pill teal">
                    <Icon name="TbClockCheck" size={18} />
                    <span class="sr-only">{activityLabels.recent}:</span>
                    <span>{format.format(counts.recent)}</span>
                </div>
            </Tooltip>
        </li>
        <li>
            <Tooltip text={activityLabels.idle} block>
                <div class="stat-pill yellow">
                    <Icon name="TbClockPause" size={18} />
                    <span class="sr-only">{activityLabels.idle}:</span>
                    <span>{format.format(counts.idle)}</span>
                </div>
            </Tooltip>
        </li>
        <li>
            <Tooltip text={activityLabels.stale} block>
                <div class="stat-pill red">
                    <Icon name="TbClockExclamation" size={18} />
                    <span class="sr-only">{activityLabels.stale}:</span>
                    <span>{format.format(counts.stale)}</span>
                </div>
            </Tooltip>
        </li>
    </ul>
{/snippet}

<Overlay
    title={t('common.field.active-sessions')}
    icon="TbRadar"
    tone="teal"
    width={500}
    drawer
    {close}
>
    {#if actionError}
        <p class="alert" role="alert">{actionError}</p>
    {/if}
    {#if loading}
        <SessionScanProgress
            completed={progress?.completed ?? 0}
            total={progress?.total ?? 0}
            percent={progress?.percent ?? 0}
        />
    {:else}
        <div class="results">
            <FormCard
                title={format.format(target.kind === 'node' ? users.length : ips.length)}
                description={target.kind === 'node'
                    ? t('node-active-sessions.drawer.widget.active-users-on-this-node')
                    : t('active-sessions-drawer.widget.active-ips-across-nodes')}
                icon={target.kind === 'user' ? 'TbRadar' : 'TbUser'}
                headingSize="lg"
                tone="teal"
                {...!error && ips.length ? { children: summaryStats } : {}}
            >
                {#snippet actions()}
                    <ActionIcon
                        icon="TbQuestionMark"
                        label={t('active-sessions-drawer.widget.requirements')}
                        size={34}
                        iconSize={20}
                        tone="yellow"
                        onclick={() => (requirements = true)}
                    />
                    {#if target.kind === 'user'}
                        <ActionIcon
                            icon="PiLinkBreak"
                            tone="orange"
                            size={34}
                            iconSize={20}
                            label={dropLabel({ kind: 'all' })}
                            disabled={sending}
                            onclick={() => void drop({ kind: 'all' }, target.name)}
                        />
                    {/if}
                    <ActionIcon
                        icon="TbRefresh"
                        label={t('common.action.refresh')}
                        size={34}
                        iconSize={20}
                        tone="indigo"
                        disabled={loading || sending}
                        onclick={() => void refresh()}
                    />
                {/snippet}
            </FormCard>
            {#if error}
                <p class="alert" role="alert">
                    {t('active-sessions-drawer.widget.job-failed-description')} {error}
                </p>
            {:else if target.kind === 'user'}
                {#each nodes as node (node.nodeUuid)}
                    {const selection = $derived({ kind: 'node' as const, nodeUuid: node.nodeUuid })}
                    {const countryFlag = $derived(flag(node.countryCode))}
                    <article class="session-card">
                        <header class="card-header">
                            <h3>
                                {#if countryFlag}
                                    <span class="node-flag" role="img" aria-label={node.countryCode}
                                        >{countryFlag}</span
                                    >
                                {:else}
                                    <ThemeIcon
                                        icon="TbServer"
                                        tone="blue"
                                        size={34}
                                        iconSize={20}
                                    />
                                {/if}
                                <a
                                    class="card-title"
                                    href={p('/dashboard/open/node/:id', {
                                        params: { id: node.nodeUuid }
                                    })}
                                    >{node.nodeName}</a
                                >
                            </h3>
                            <div class="card-actions">
                                <span class="count" title={t('sessions-explorer.widget.total-ips')}>
                                    {format.format(node.ips.length)}
                                </span>
                                <ActionIcon
                                    icon="PiLinkBreak"
                                    tone="orange"
                                    size={34}
                                    iconSize={18}
                                    label={dropLabel(selection)}
                                    disabled={sending}
                                    onclick={() => void drop(selection, node.nodeName)}
                                />
                            </div>
                        </header>
                        {#if node.ips.length}
                            <SessionIps ips={node.ips} copy={notifyCopied} {now}>
                                {#snippet actions(session)}
                                    {const ipSelection = $derived({
                                        kind: 'ip' as const,
                                        nodeUuid: node.nodeUuid,
                                        ip: session.ip
                                    })}
                                    <ActionIcon
                                        icon="PiLinkBreak"
                                        tone="orange"
                                        size={36}
                                        iconSize={18}
                                        label={dropLabel(ipSelection)}
                                        disabled={sending}
                                        onclick={() =>
                                            void drop(
                                                ipSelection,
                                                `${session.ip} · ${node.nodeName}`
                                            )}
                                    />
                                {/snippet}
                            </SessionIps>
                        {:else}
                            <EmptyState icon="TbRadar" label={t('common.message.nothing-found')} />
                        {/if}
                    </article>
                {:else}
                    <EmptyState
                        icon="TbRadar"
                        label={t('common.message.nothing-found')}
                        iconSize={48}
                    />
                {/each}
            {:else if users.length}
                <div class="session-sort">
                    {#each sortOptions as option (option.value)}
                        <button
                            type="button"
                            class="mantine-UnstyledButton-root sort-tab"
                            aria-pressed={sort === option.value}
                            onclick={() => {
                                sort = option.value
                                page = 0
                            }}
                        >
                            <Icon name={option.icon} size={16} />
                            <span>{option.label}</span>
                        </button>
                    {/each}
                </div>
                <div class="cards">
                    {#each sortedUsers.slice(
                        page * pageSize,
                        (page + 1) * pageSize
                    ) as user (user.userId)}
                        {const userHref = $derived(
                            p('/dashboard/open/user/:id', {
                                params: { id: String(user.userId) }
                            })
                        )}
                        <article class="session-card">
                            <header class="card-header">
                                <h3>
                                    <ActionIcon
                                        icon="PiUserCircle"
                                        label={t('node-active-session.item.widget.view-user')}
                                        href={userHref}
                                        tone="cyan"
                                        size={34}
                                        iconSize={20}
                                    />
                                    <a
                                        class="card-title"
                                        href={userHref}
                                        title={t('node-active-session.item.widget.view-user')}
                                        >{user.userId}</a
                                    >
                                </h3>
                                <span class="count" title={t('sessions-explorer.widget.total-ips')}>
                                    {format.format(user.ips.length)}
                                </span>
                            </header>
                            {#if user.ips.length}
                                <SessionIps ips={user.ips} copy={notifyCopied} {now} />
                            {:else}
                                <EmptyState
                                    icon="TbRadar"
                                    label={t('common.message.nothing-found')}
                                />
                            {/if}
                        </article>
                    {/each}
                </div>
                {#if totalPages > 1}
                    <div class="button-row pagination">
                        <Button disabled={page === 0} onclick={() => page--}>
                            {t('common.action.previous')}
                        </Button>
                        <span class="page-info"> {page + 1} / {totalPages} </span>
                        <Button disabled={page + 1 >= totalPages} onclick={() => page++}>
                            {t('common.action.next')}
                        </Button>
                    </div>
                {/if}
            {:else}
                <EmptyState
                    icon="TbRadar"
                    label={t('common.message.nothing-found')}
                    iconSize={48}
                />
            {/if}
        </div>
    {/if}
</Overlay>
{#if requirements}
    <Overlay
        title={t('active-sessions-drawer.widget.requirements')}
        icon="TbAlertTriangle"
        tone="yellow"
        width={480}
        close={() => (requirements = false)}
    >
        <div class="requirements-body">
            {#if target.kind === 'user'}
                <p>
                    {t('active-sessions-drawer.widget.warning-version', {
                        version: '2.7.0'
                    }).replace(/<\/?highlight>/g, '')}
                </p>
            {:else}
                <p>
                    {t('active-sessions-drawer.widget.warning-n-plus-one').replace(
                        /<\/?highlight>/g,
                        ''
                    )}
                </p>
            {/if}
            <p>
                {t('active-sessions-drawer.widget.warning-activity').replace(/<\/?highlight>/g, '')}
            </p>
        </div>
    </Overlay>
{/if}

<style>
    .results {
        display: grid;
        gap: var(--mantine-spacing-md);
        min-width: 0;
    }

    .cards {
        display: grid;
        gap: var(--mantine-spacing-sm);
        min-width: 0;
    }

    .alert {
        margin: 0 0 var(--mantine-spacing-sm);
        padding: var(--mantine-spacing-xs) var(--mantine-spacing-sm);
        border: 1px solid color-mix(in srgb, var(--mantine-color-red-6) 30%, transparent);
        border-radius: var(--mantine-radius-md);
        background: var(--mantine-color-red-light);
        color: var(--mantine-color-red-light-color);
        font-size: var(--mantine-font-size-sm);
    }

    .results > .alert {
        margin: 0;
    }

    .distinct-row {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-sm);
        padding-block-end: var(--mantine-spacing-md);
        border-block-end: 1px solid var(--gw-divider);
    }

    .distinct-text {
        display: grid;
        min-width: 0;
    }

    .distinct-text strong {
        color: var(--mantine-color-bright);
        font-size: var(--mantine-font-size-md);
        font-weight: 600;
        line-height: 1.25;
        font-variant-numeric: tabular-nums;
    }

    .distinct-text span {
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-xs);
        line-height: var(--mantine-line-height-xs);
    }

    .ip-stats {
        display: grid;
        grid-template-columns: repeat(3, minmax(0, 1fr));
        gap: var(--mantine-spacing-xs);
        list-style: none;
        margin: 0;
        padding: 0;
    }

    .ip-stats li {
        min-width: 0;
    }

    .ip-stats li :global(.tooltip-trigger) {
        display: flex;
        width: 100%;
    }

    .stat-pill {
        display: flex;
        align-items: center;
        justify-content: center;
        gap: 6px;
        width: 100%;
        padding: 8px 6px;
        border: 1px solid var(--pill-border);
        border-radius: var(--mantine-radius-md);
        background: var(--pill-bg);
        color: var(--pill-ink);
        font-size: var(--mantine-font-size-sm);
        font-weight: 700;
        font-variant-numeric: tabular-nums;
    }

    .stat-pill.teal {
        --pill-border: color-mix(in srgb, var(--mantine-color-teal-6) 30%, transparent);
        --pill-bg: var(--mantine-color-teal-light);
        --pill-ink: var(--mantine-color-teal-light-color);
    }

    .stat-pill.yellow {
        --pill-border: color-mix(in srgb, var(--mantine-color-yellow-6) 30%, transparent);
        --pill-bg: var(--mantine-color-yellow-light);
        --pill-ink: var(--mantine-color-yellow-light-color);
    }

    .stat-pill.red {
        --pill-border: color-mix(in srgb, var(--mantine-color-red-6) 30%, transparent);
        --pill-bg: var(--mantine-color-red-light);
        --pill-ink: var(--mantine-color-red-light-color);
    }

    .session-sort {
        display: flex;
        flex-wrap: wrap;
        gap: var(--mantine-spacing-xs);
    }

    .sort-tab {
        display: inline-flex;
        flex: 1 1 auto;
        align-items: center;
        justify-content: center;
        gap: 6px;
        min-height: 36px;
        padding: 6px var(--mantine-spacing-sm);
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
        color: var(--mantine-color-text);
        font-size: var(--mantine-font-size-sm);
        font-weight: 600;
        white-space: nowrap;
        cursor: pointer;
    }

    .sort-tab:hover {
        background: var(--mantine-color-default-hover);
    }

    .sort-tab[aria-pressed="true"] {
        color: var(--mantine-primary-color-light-color);
        background: var(--mantine-primary-color-light);
        border-color: color-mix(in srgb, var(--mantine-primary-color-6) 30%, transparent);
    }

    .session-card {
        display: grid;
        gap: var(--mantine-spacing-xs);
        min-width: 0;
        padding: var(--mantine-spacing-md);
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
    }

    .card-header,
    .card-header h3,
    .card-actions {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
    }

    .card-header {
        justify-content: space-between;
        padding-block-end: var(--mantine-spacing-xs);
        border-block-end: 1px solid var(--gw-divider);
        min-width: 0;
    }

    .card-header h3 {
        margin: 0;
        min-width: 0;
        font-size: var(--mantine-h5-font-size);
        line-height: var(--mantine-h5-line-height);
    }

    .card-actions {
        flex: none;
    }

    .node-flag {
        font-size: 1.25em;
        line-height: 1;
        flex: none;
    }

    .card-title {
        color: var(--mantine-color-bright);
        font-weight: 600;
        text-decoration: none;
        overflow-wrap: anywhere;
    }

    .card-title:hover {
        text-decoration: underline;
    }

    .count {
        flex: none;
        min-width: 1.9rem;
        padding: 0.2rem 0.5rem;
        border: 1px solid var(--mantine-color-default-border);
        border-radius: var(--mantine-radius-md);
        background: var(--mantine-color-default);
        color: var(--mantine-color-text);
        font-size: var(--mantine-font-size-xs);
        font-weight: 700;
        font-variant-numeric: tabular-nums;
        text-align: center;
    }

    .pagination {
        align-items: center;
        justify-content: space-between;
    }

    .page-info {
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-sm);
        font-variant-numeric: tabular-nums;
    }

    .requirements-body {
        display: grid;
        gap: var(--mantine-spacing-sm);
    }

    .requirements-body p {
        margin: 0;
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-sm);
        line-height: var(--mantine-line-height-sm);
    }

    .sr-only {
        position: absolute;
        width: 1px;
        height: 1px;
        overflow: hidden;
        clip-path: inset(50%);
        white-space: nowrap;
    }
</style>
