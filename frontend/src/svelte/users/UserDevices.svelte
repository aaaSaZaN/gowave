<script lang="ts">
    import {
        DeleteAllUserHwidDevicesCommand,
        DeleteUserHwidDeviceCommand
    } from '@remnawave/backend-contract'
    import { formatTimeUtil } from '@shared/utils/time-utils'
    import { createMutation, createQuery } from '@tanstack/svelte-query'
    import { submitCommand } from '../commands'
    import { locale } from '../i18n.svelte'
    import { queryClient } from '../query-client'
    import { ipDetailsUrl } from '../torrent-reports/queries'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import CopyableField from '../ui/CopyableField.svelte'
    import FormCard from '../ui/FormCard.svelte'
    import { notifications } from '../ui/notification-state.svelte'
    import Overlay from '../ui/Overlay.svelte'
    import ThemeIcon from '../ui/ThemeIcon.svelte'
    import { desktopPlatformIcon, mobilePlatformIcon } from './device-platform'
    import { type HwidDevice, userDevicesQuery } from './queries'
    import UserRecordsTable, { type RecordColumn } from './UserRecordsTable.svelte'

    type DeviceColumn =
        | 'platform'
        | 'hwid'
        | 'requestIp'
        | 'deviceModel'
        | 'userAgent'
        | 'createdAt'
        | 'updatedAt'
    let { userId, close }: { userId: number; close: () => void } = $props()
    let t = $derived(locale.t)
    let confirmation = $state<{ hwid?: string }>()
    let collator = $derived(new Intl.Collator(locale.language, { numeric: true }))
    let columns = $derived<RecordColumn<HwidDevice, DeviceColumn>[]>([
        {
            key: 'platform',
            label: 'Platform',
            width: 190,
            filter: (device) => device.platform ?? '',
            sortValue: (device) => device.platform ?? ''
        },
        {
            key: 'hwid',
            label: 'HWID',
            width: 160,
            filter: (device) => device.hwid,
            sortValue: (device) => device.hwid
        },
        {
            key: 'requestIp',
            label: t('common.field.ip-address'),
            width: 200,
            filter: (device) => device.requestIp ?? '',
            sortValue: (device) => device.requestIp ?? ''
        },
        {
            key: 'deviceModel',
            label: t('get-hwid-user-devices.feature.model'),
            width: 220,
            filter: (device) => `${device.deviceModel ?? ''} ${device.osVersion ?? ''}`,
            sortValue: (device) => device.deviceModel ?? ''
        },
        {
            key: 'userAgent',
            label: t('common.field.user-agent'),
            width: 240,
            filter: (device) => device.userAgent ?? '',
            sortValue: (device) => device.userAgent ?? ''
        },
        {
            key: 'createdAt',
            label: t('get-hwid-user-devices.feature.added'),
            width: 220,
            sortValue: (device) => device.createdAt
        },
        {
            key: 'updatedAt',
            label: 'Updated',
            width: 220,
            sortValue: (device) => device.updatedAt
        }
    ])

    const devices = createQuery(() => userDevicesQuery(userId))
    const removal = createMutation(() => ({
        mutationFn: async (hwid: string | undefined) => {
            const query = userDevicesQuery(userId)
            await queryClient.cancelQueries({ queryKey: query.queryKey })
            const result =
                hwid === undefined
                    ? await submitCommand(DeleteAllUserHwidDevicesCommand, { userId })
                    : await submitCommand(DeleteUserHwidDeviceCommand, { userId, hwid })
            queryClient.setQueryData(query.queryKey, result)
            await queryClient.invalidateQueries({ queryKey: ['hwid'] })
        },
        onSuccess: () =>
            notifications.show({
                title: t('common.message.success'),
                message: t('common.message.operation-completed'),
                color: 'teal'
            })
    }))

    function deviceModelText(device: HwidDevice): string {
        const model = device.deviceModel || '–'
        return device.osVersion ? `${model} (${device.osVersion})` : model
    }

    function remove(): void {
        if (removal.isPending || !confirmation) return
        removal.mutate(confirmation.hwid)
        confirmation = undefined
    }
</script>

<Overlay
    class="hwid-modal"
    title={t('get-hwid-user-devices.feature.hwid-devices')}
    icon="TbDevices"
    tone="violet"
    width={1500}
    {close}
>
    <div class="layout">
        <FormCard
            title={String(devices.data?.devices.length ?? 0)}
            description={t('get-hwid-user-devices.feature.devices')}
            icon="TbDevices"
            tone="indigo"
            headingSize="xl"
        >
            {#snippet actions()}
                <div class="summary-actions">
                    <ActionIcon
                        icon="TbRefresh"
                        tone="indigo"
                        size={34}
                        iconSize={20}
                        label={t('common.action.refresh')}
                        disabled={devices.isFetching || removal.isPending}
                        onclick={() => void devices.refetch()}
                    />
                    <ActionIcon
                        icon="TbTrash"
                        tone="red"
                        size={34}
                        iconSize={20}
                        label={t('get-hwid-user-devices.feature.delete-all-devices')}
                        disabled={removal.isPending}
                        onclick={() => (confirmation = {})}
                    />
                </div>
            {/snippet}
        </FormCard>
        {#if devices.error || removal.error}
            <p role="alert">{devices.error?.message || removal.error?.message}</p>
        {/if}
        <UserRecordsTable
            records={devices.data?.devices ?? []}
            {columns}
            rowKey={(device) => device.hwid}
            defaultSort="createdAt"
            label={t('get-hwid-user-devices.feature.hwid-devices')}
            pending={devices.isPending}
            rowHeight={52}
            minColumnWidth={100}
            tieBreak={(a, b) => collator.compare(a.hwid, b.hwid)}
        >
            {#snippet cell(device, field, copy)}
                {#if field === 'platform'}
                    <span class="platform-cell">
                        <ThemeIcon
                            icon={desktopPlatformIcon(device.platform)}
                            tone="indigo"
                            size={34}
                            iconSize={20}
                        />
                        <span class="platform-name"
                            >{device.platform || t('get-hwid-user-devices.feature.unknown')}</span
                        >
                    </span>
                {:else if field === 'hwid' || field === 'userAgent'}
                    {@const value = device[field]}
                    {#if value}
                        <button
                            class="mantine-UnstyledButton-root cell-copy"
                            type="button"
                            title={value}
                            onclick={() => copy(value)}
                        >
                            {value}
                        </button>
                    {:else}
                        –
                    {/if}
                {:else if field === 'requestIp'}
                    {#if device.requestIp}
                        <a href={ipDetailsUrl(device.requestIp)} target="_blank" rel="noreferrer"
                            >{device.requestIp}</a
                        >
                    {:else}
                        –
                    {/if}
                {:else if field === 'createdAt' || field === 'updatedAt'}
                    <time datetime={device[field].toISOString()}
                        >{formatTimeUtil({
                            time: device[field],
                            template: 'TIME_FIRST_DATETIME',
                            language: locale.language
                        })}</time
                    >
                {:else}
                    {deviceModelText(device)}
                {/if}
            {/snippet}
            {#snippet rowAction(device)}
                <ActionIcon
                    icon="TbTrash"
                    tone="red"
                    size={28}
                    iconSize={16}
                    label={t('get-hwid-user-devices.feature.delete-device')}
                    disabled={removal.isPending}
                    onclick={() => (confirmation = { hwid: device.hwid })}
                />
            {/snippet}
            {#snippet mobileHeader(device, index)}
                <ThemeIcon
                    icon={mobilePlatformIcon(device.platform)}
                    tone="indigo"
                    size={34}
                    iconSize={20}
                />
                <strong>#{index + 1}</strong>
                <ActionIcon
                    icon="PiTrash"
                    tone="red"
                    size={34}
                    iconSize={20}
                    label={t('get-hwid-user-devices.feature.delete-device')}
                    disabled={removal.isPending}
                    onclick={() => (confirmation = { hwid: device.hwid })}
                />
            {/snippet}
            {#snippet mobileFields(device)}
                <CopyableField label="HWID" value={device.hwid} size="sm" />
                <div class="mobile-ip-row">
                    <CopyableField
                        label={t('common.field.ip-address')}
                        value={device.requestIp || '-'}
                        size="sm"
                    />
                    {#if device.requestIp}
                        <ActionIcon
                            icon="TbExternalLink"
                            tone="cyan"
                            size={34}
                            iconSize={18}
                            label={t('common.action.open')}
                            href={ipDetailsUrl(device.requestIp)}
                            target="_blank"
                            rel="noreferrer"
                        />
                    {/if}
                </div>
                <div class="mobile-pair">
                    <CopyableField
                        label={t('common.field.platform')}
                        value={device.platform || t('get-hwid-user-devices.feature.unknown')}
                        size="sm"
                    />
                    <CopyableField
                        label={t('common.field.os-version')}
                        value={device.osVersion || t('get-hwid-user-devices.feature.unknown')}
                        size="sm"
                    />
                </div>
                <CopyableField
                    label={t('get-hwid-user-devices.feature.model')}
                    value={device.deviceModel || t('get-hwid-user-devices.feature.unknown')}
                    size="sm"
                />
                <CopyableField
                    label={t('common.field.user-agent')}
                    value={device.userAgent || '-'}
                    size="sm"
                />
                <CopyableField
                    label={t('get-hwid-user-devices.feature.added')}
                    value={formatTimeUtil({
                        time: device.createdAt,
                        template: 'TIME_FIRST_DATETIME',
                        language: locale.language
                    })}
                    size="sm"
                />
                <CopyableField
                    label="Updated"
                    value={formatTimeUtil({
                        time: device.updatedAt,
                        template: 'TIME_FIRST_DATETIME',
                        language: locale.language
                    })}
                    size="sm"
                />
            {/snippet}
        </UserRecordsTable>
    </div>
</Overlay>

{#if confirmation}
    <Overlay
        title={t('common.action.confirm-action')}
        icon="TbTrash"
        tone="red"
        width={440}
        close={() => (confirmation = undefined)}
    >
        <p>{t('common.message.confirm-action-description')}</p>
        <div class="footer">
            <Button variant="subtle" onclick={() => (confirmation = undefined)}
                >{t('common.action.cancel')}</Button
            >
            <Button variant="soft" color="red" onclick={remove}>{t('common.action.delete')}</Button>
        </div>
    </Overlay>
{/if}

<style>
    :global(.panel-overlay.hwid-modal.modal) {
        width: min(1500px, 90vw);
    }
    .layout {
        display: grid;
        gap: var(--mantine-spacing-md);
        min-width: 0;
    }
    .summary-actions,
    .footer {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
    }
    .footer {
        justify-content: end;
    }
    .platform-cell {
        display: flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
        min-width: 0;
    }
    .platform-name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }
    .mobile-pair {
        display: grid;
        grid-template-columns: repeat(2, minmax(0, 1fr));
        gap: var(--mantine-spacing-xs);
    }
</style>
