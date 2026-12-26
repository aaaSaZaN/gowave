<script lang="ts">
    import { formatRelativeDateUtil, formatTimeUtil } from '@shared/utils/time-utils'
    import type { Snippet } from 'svelte'
    import { locale } from '../i18n.svelte'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import CopyableField from '../ui/CopyableField.svelte'
    import Icon from '../ui/Icon.svelte'
    import type { IconName } from '../ui/icons'
    import Tooltip from '../ui/Tooltip.svelte'
    import { type SessionIp, sessionActivity } from './scan'

    let {
        actions,
        ips,
        now,
        search = '',
        copy
    }: {
        actions?: Snippet<[SessionIp]> | undefined
        ips: SessionIp[]
        now?: number | undefined
        search?: string | undefined
        copy?: ((ip: string) => void) | undefined
    } = $props()
    let t = $derived(locale.t)
    let limit = $state(20)
    let visible = $derived(
        search
            ? [
                  ...ips.filter(({ ip }) => ip.includes(search)),
                  ...ips.filter(({ ip }) => !ip.includes(search))
              ]
            : ips
    )
    let date = $derived(
        new Intl.DateTimeFormat(locale.language, { dateStyle: 'medium', timeStyle: 'medium' })
    )

    function activityMeta(activity: ReturnType<typeof sessionActivity> | undefined): {
        icon: IconName
        color: string
    } {
        switch (activity) {
            case 'recent':
                return { icon: 'TbClockCheck', color: 'var(--mantine-color-teal-6)' }
            case 'idle':
                return { icon: 'TbClockPause', color: 'var(--mantine-color-yellow-6)' }
            case 'stale':
                return { icon: 'TbClockExclamation', color: 'var(--mantine-color-red-6)' }
            default:
                return { icon: 'TbClock', color: 'var(--mantine-color-dimmed)' }
        }
    }
</script>

<ul class="ips">
    {#each visible.slice(0, limit) as session, index (`${session.ip}-${index}`)}
        {const lastSeen = $derived(new Date(session.lastSeen))}
        {const activity = $derived(now === undefined ? undefined : sessionActivity(lastSeen, now))}
        {const meta = $derived(activityMeta(activity))}
        <li class={{ matching: search && session.ip.includes(search) }}>
            <ActionIcon
                icon="TbExternalLink"
                label={`IP Info: ${session.ip}`}
                href={`https://ipinfo.io/${encodeURIComponent(session.ip)}`}
                target="_blank"
                rel="noopener noreferrer"
                tone="cyan"
                size={36}
                iconSize={18}
            />
            <div class="ip-copy-wrap">
                <CopyableField
                    size="sm"
                    value={session.ip}
                    ariaLabel={session.ip}
                    oncopy={(ok) => {
                        if (ok) copy?.(session.ip)
                    }}
                >
                    {#snippet left()}
                        <Tooltip multiline placement="top">
                            {#snippet tip()}
                                <div class="seen-tip">
                                    <strong
                                        >{formatRelativeDateUtil(
                                            lastSeen,
                                            t,
                                            locale.language
                                        )}</strong
                                    >
                                    <span class="seen-tip-date"
                                        >{formatTimeUtil({
                                            time: lastSeen,
                                            template: 'TIME_FIRST_DATETIME',
                                            language: locale.language
                                        })}</span
                                    >
                                </div>
                            {/snippet}
                            <button
                                type="button"
                                class="mantine-UnstyledButton-root seen-clock"
                                style:color={meta.color}
                                aria-label={date.format(lastSeen)}
                            >
                                <Icon name={meta.icon} size={16} />
                            </button>
                        </Tooltip>
                    {/snippet}
                </CopyableField>
            </div>
            {@render actions?.(session)}
        </li>
    {/each}
</ul>
{#if visible.length > limit}
    <div class="load-more">
        <Button variant="default" onclick={() => (limit += 20)}>
            {t('common.action.load-more')}
        </Button>
    </div>
{/if}

<style>
    .ips {
        display: grid;
        gap: 0;
        list-style: none;
        margin: 0;
        padding: 0;
        min-width: 0;
    }
    .ips li {
        display: flex;
        align-items: center;
        flex-wrap: nowrap;
        gap: var(--mantine-spacing-xs);
        padding: 4px 0;
        min-width: 0;
        border-radius: var(--mantine-radius-md);
        transition:
            background-color 140ms ease-out,
            box-shadow 140ms ease-out;
    }
    .ip-copy-wrap {
        flex: 1;
        min-width: 0;
    }
    /* Keep the field border and leave the last octets clear of the background fade. */
    .ip-copy-wrap :global(.input-wrapper[data-variant="default"]::after) {
        content: none;
    }
    .ip-copy-wrap :global(.copy-input) {
        text-overflow: ellipsis;
    }
    .seen-clock {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        padding: 4px;
        border-radius: var(--mantine-radius-sm);
        cursor: help;
    }
    .seen-tip {
        display: grid;
        gap: 2px;
        padding: 2px;
        font-size: var(--mantine-font-size-xs);
    }
    .seen-tip strong {
        color: var(--gw-tooltip-text, var(--mantine-color-white));
        font-weight: 600;
    }
    .seen-tip-date {
        color: var(--mantine-color-dimmed);
        font-family: var(--mantine-font-family-monospace);
    }
    .ips .matching {
        padding-inline: 6px;
        background: linear-gradient(
            90deg,
            color-mix(in srgb, var(--mantine-color-teal-5) 16%, transparent) 0%,
            color-mix(in srgb, var(--mantine-color-teal-5) 4%, transparent) 60%,
            transparent 100%
        );
        box-shadow: inset 2px 0 0 0 var(--mantine-color-teal-5);
    }
    .load-more {
        display: flex;
        justify-content: center;
        padding-block-start: var(--mantine-spacing-xs);
    }
</style>
