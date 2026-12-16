<script lang="ts">
    import {
        GetUserAccessibleNodesCommand,
        GetUserSubscriptionRequestHistoryCommand
    } from '@remnawave/backend-contract'
    import { formatTimeUtil } from '@shared/utils/time-utils'
    import { createQuery } from '@tanstack/svelte-query'
    import { callCommand } from '../commands'
    import { locale } from '../i18n.svelte'
    import { flag } from '../nodes/analytics'
    import RouteLoading from '../RouteLoading.svelte'
    import { ipDetailsUrl } from '../torrent-reports/queries'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import CopyableField from '../ui/CopyableField.svelte'
    import EmptyState from '../ui/EmptyState.svelte'
    import FormCard from '../ui/FormCard.svelte'
    import Icon from '../ui/Icon.svelte'
    import ThemeIcon from '../ui/ThemeIcon.svelte'
    import { usersQueryKey } from './queries'
    import UserRecordsTable, { type RecordColumn } from './UserRecordsTable.svelte'

    let { userId, section }: { userId: number; section: 'access' | 'history' } = $props()
    let t = $derived(locale.t)
    type Request = GetUserSubscriptionRequestHistoryCommand.Response['response']['records'][number]
    type HistoryColumn =
        | 'id'
        | 'requestIp'
        | 'userAgent'
        | 'requestAt'
        | 'srrRuleName'
        | 'srrResponseType'

    let columns = $derived<RecordColumn<Request, HistoryColumn>[]>([
        {
            key: 'id',
            label: 'ID',
            width: 90,
            filter: (record) => String(record.id),
            sortValue: (record) => record.id
        },
        {
            key: 'requestIp',
            label: t('common.field.ip-address'),
            width: 200,
            filter: (record) => record.requestIp ?? '',
            sortValue: (record) => record.requestIp ?? ''
        },
        {
            key: 'userAgent',
            label: t('common.field.user-agent'),
            width: 380,
            filter: (record) => record.userAgent ?? '',
            sortValue: (record) => record.userAgent ?? ''
        },
        {
            key: 'requestAt',
            label: t('common.field.request-at'),
            width: 240,
            sortValue: (record) => record.requestAt
        },
        {
            key: 'srrRuleName',
            label: t('use-srh-inspector-table-columns.rule-name'),
            width: 210,
            filter: (record) => record.srrRuleName ?? '',
            sortValue: (record) => record.srrRuleName ?? ''
        },
        {
            key: 'srrResponseType',
            label: t('use-srh-inspector-table-columns.response-type'),
            width: 210,
            filter: (record) => record.srrResponseType,
            sortValue: (record) => record.srrResponseType
        }
    ])

    function formatRequestAt(requestAt: Date): string {
        return formatTimeUtil({
            time: requestAt,
            template: 'TIME_FIRST_DATETIME',
            language: locale.language
        })
    }

    const history = createQuery(() => ({
        queryKey: [...usersQueryKey, 'getUserSubscriptionRequestHistory', { userId }],
        queryFn: ({ signal }) =>
            callCommand(
                {
                    ...GetUserSubscriptionRequestHistoryCommand,
                    TSQ_url: GetUserSubscriptionRequestHistoryCommand.url(String(userId))
                },
                { signal }
            ),
        enabled: section === 'history',
        staleTime: 60_000
    }))

    const nodes = createQuery(() => ({
        queryKey: [...usersQueryKey, 'getUserAccessibleNodes', { userId }],
        queryFn: ({ signal }) =>
            callCommand(
                {
                    ...GetUserAccessibleNodesCommand,
                    TSQ_url: GetUserAccessibleNodesCommand.url(String(userId))
                },
                { signal }
            ),
        enabled: section === 'access',
        staleTime: 60_000
    }))
</script>

{#if section === 'access'}
    {#if nodes.isPending}
        <RouteLoading compact />
    {:else if nodes.isError}
        <p role="alert">{nodes.error.message}</p>
    {:else if nodes.data.activeNodes.length}
        <div class="tree">
            {#each nodes.data.activeNodes as node (node.uuid)}
                <details>
                    <summary>
                        <Icon name="TbChevronRight" size={16} />
                        {flag(node.countryCode)} {node.nodeName}
                        <span class="profile"
                            ><Icon name="XrayLogo" size={14} />{node.configProfileName}</span
                        >
                        <b>{node.activeSquads.length}</b>
                    </summary>
                    <div class="branch">
                        {#each node.activeSquads as squad (squad.squadName)}
                            <details>
                                <summary>
                                    <Icon name="TbChevronRight" size={16} />
                                    <Icon name="TbCirclesRelation" size={16} />{squad.squadName}
                                    <b>{squad.activeInbounds.length}</b>
                                </summary>
                                <ul class="branch">
                                    {#each squad.activeInbounds as inbound}
                                        <li><Icon name="PiTag" size={14} />{inbound}</li>
                                    {/each}
                                </ul>
                            </details>
                        {/each}
                    </div>
                </details>
            {/each}
        </div>
    {:else}
        <EmptyState icon="TbServer" label={t('common.message.no-data-available')} />
    {/if}
{:else}
    <div class="history-layout">
        <FormCard
            title={String(history.data?.total ?? 0)}
            description={t('user-subscription-requests-drawer.widget.total-records')}
            icon="TbDevices"
            tone="indigo"
            headingSize="xl"
        >
            {#snippet actions()}
                <ActionIcon
                    icon="TbRefresh"
                    tone="indigo"
                    size={34}
                    iconSize={20}
                    label={t('common.action.refresh')}
                    disabled={history.isFetching}
                    onclick={() => void history.refetch()}
                />
            {/snippet}
        </FormCard>
        {#if history.isError}
            <p role="alert">{history.error.message}</p>
        {/if}
        <UserRecordsTable
            records={history.data?.records ?? []}
            {columns}
            rowKey={(record) => record.id}
            defaultSort="requestAt"
            label={t('common.field.subscription-request-history')}
            pending={history.isPending}
            emptyIcon="TbDevices"
            emptyText={t('common.message.nothing-found')}
            tieBreak={(a, b) => b.id - a.id}
        >
            {#snippet cell(record, column, copy)}
                {#if column === 'requestIp'}
                    {#if record.requestIp}
                        <a target="_blank" rel="noreferrer" href={ipDetailsUrl(record.requestIp)}
                            >{record.requestIp}</a
                        >
                    {:else}
                        –
                    {/if}
                {:else if column === 'userAgent' ||
                    column === 'srrRuleName' ||
                    column === 'srrResponseType'}
                    {@const raw = record[column]}
                    {#if raw}
                        <button
                            class="mantine-UnstyledButton-root cell-copy"
                            type="button"
                            title={raw}
                            onclick={() => copy(raw)}
                        >
                            {raw}
                        </button>
                    {:else}
                        –
                    {/if}
                {:else if column === 'requestAt'}
                    <time datetime={record.requestAt.toISOString()}
                        >{formatRequestAt(record.requestAt)}</time
                    >
                {:else}
                    {record.id}
                {/if}
            {/snippet}
            {#snippet mobileHeader(record)}
                <ThemeIcon icon="TbViewfinder" tone="cyan" size={34} iconSize={20} />
                <strong>#{record.id}</strong>
            {/snippet}
            {#snippet mobileFields(record)}
                <div class="mobile-ip-row">
                    <CopyableField
                        label={t('common.field.ip-address')}
                        value={record.requestIp || '-'}
                        size="sm"
                    />
                    {#if record.requestIp}
                        <ActionIcon
                            icon="TbExternalLink"
                            tone="cyan"
                            size={34}
                            iconSize={18}
                            label={t('common.action.open')}
                            href={ipDetailsUrl(record.requestIp)}
                            target="_blank"
                            rel="noreferrer"
                        />
                    {/if}
                </div>
                <CopyableField
                    label={t('common.field.user-agent')}
                    value={record.userAgent || '-'}
                    size="sm"
                />
                <CopyableField
                    label={t('use-srh-inspector-table-columns.rule-name')}
                    value={record.srrRuleName || '-'}
                    size="sm"
                />
                <CopyableField
                    label={t('use-srh-inspector-table-columns.response-type')}
                    value={record.srrResponseType}
                    size="sm"
                />
                <CopyableField
                    label={t('common.field.request-at')}
                    value={formatRequestAt(record.requestAt)}
                    size="sm"
                />
            {/snippet}
        </UserRecordsTable>
    </div>
{/if}

<style>
    .tree {
        border: 1px solid var(--gw-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
        padding: var(--mantine-spacing-xs);
    }
    .branch {
        margin: 0 0 0 8px;
        padding-inline-start: 17px;
        border-inline-start: 1px solid var(--gw-border);
        list-style: none;
    }
    summary,
    li,
    .profile {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
        font-size: var(--mantine-font-size-sm);
    }
    summary,
    li {
        padding: 4px 0;
    }
    summary {
        cursor: pointer;
        list-style: none;
    }
    summary::-webkit-details-marker {
        display: none;
    }
    details[open] > summary > :global(svg:first-child) {
        transform: rotate(90deg);
    }
    .profile {
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-xs);
    }
    b {
        margin-inline-start: auto;
        padding-inline: 6px;
        border-radius: var(--mantine-radius-sm);
        background: var(--mantine-color-default-hover);
        font-size: var(--mantine-font-size-xs);
    }
    .history-layout {
        display: grid;
        gap: var(--mantine-spacing-md);
        min-width: 0;
    }
</style>
