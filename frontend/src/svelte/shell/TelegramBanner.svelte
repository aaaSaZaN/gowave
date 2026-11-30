<script lang="ts">
    import {
        readMiscPreferences,
        writeMiscPreferences
    } from '@entities/dashboard/misc-store/storage'
    import { onMount } from 'svelte'
    import { locale } from '../i18n.svelte'
    import Button from '../ui/Button.svelte'
    import Icon from '../ui/Icon.svelte'

    const url = new URL(__TELEGRAM_CHAT_URL__)
    let visible = $state(false)
    const t = $derived(locale.t)

    onMount(() => {
        if (url.hostname === 'telegram.org' && url.pathname === '/') return
        try {
            if (readMiscPreferences(localStorage).telegramBannerDismissed) return
        } catch {
            // Storage can be disabled.
        }
        visible = true
    })

    function dismiss(): void {
        visible = false
        try {
            writeMiscPreferences(localStorage, { telegramBannerDismissed: true })
        } catch {
            // Keep the banner hidden for this visit.
        }
    }
</script>

{#if visible}
    <aside class="banner" aria-label={t('telegram-banner.title')}>
        <span class="telegram-icon"><Icon name="TbBrandTelegram" size={23} /></span>
        <div>
            <strong>{t('telegram-banner.title')}</strong>
            <p>{t('telegram-banner.description')}</p>
        </div>
        <div class="actions">
            <a href={url.href} target="_blank" rel="noopener noreferrer" onclick={dismiss}>
                {t('telegram-banner.open')}
            </a>
            <Button variant="subtle" color="gray" onclick={dismiss}>
                {t('telegram-banner.dismiss')}
            </Button>
        </div>
    </aside>
{/if}

<style>
    .banner {
        --telegram-accent: light-dark(var(--mantine-color-blue-9), var(--mantine-color-blue-3));
        display: grid;
        grid-template-columns: auto minmax(0, 1fr) auto;
        align-items: center;
        gap: 10px 14px;
        margin-block-end: var(--mantine-spacing-md);
        padding: 12px 14px;
        border: 1px solid color-mix(in srgb, var(--telegram-accent) 30%, var(--gw-border));
        border-radius: var(--mantine-radius-md);
        background: color-mix(in srgb, var(--telegram-accent) 8%, var(--gw-raised-bg));
    }

    .telegram-icon {
        display: grid;
        place-items: center;
        inline-size: 40px;
        block-size: 40px;
        border-radius: var(--mantine-radius-md);
        color: var(--telegram-accent);
        background: color-mix(in srgb, var(--telegram-accent) 14%, transparent);
    }

    p {
        margin: 2px 0 0;
        color: var(--mantine-color-dimmed);
        font-size: var(--mantine-font-size-sm);
    }

    .actions {
        display: flex;
        align-items: center;
        flex-wrap: wrap;
        gap: 6px;
    }

    a {
        display: inline-flex;
        align-items: center;
        min-block-size: 36px;
        padding-inline: 12px;
        border-radius: var(--mantine-radius-md);
        background: var(--mantine-color-blue-9);
        color: white;
        font-size: var(--mantine-font-size-sm);
        font-weight: 600;
        text-decoration: none;
    }

    a:hover {
        background: var(--mantine-color-blue-8);
    }

    @media (max-width: 48rem) {
        .banner {
            grid-template-columns: auto minmax(0, 1fr);
        }

        .actions {
            grid-column: 1 / -1;
        }
    }
</style>
