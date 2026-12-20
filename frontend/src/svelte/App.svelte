<script lang="ts">
    import { logoutEvents } from '@shared/emitters/emit-logout'
    import { QueryClientProvider } from '@tanstack/svelte-query'
    import { Router } from 'sv-router'
    import { locale } from './i18n.svelte'
    import { paletteProperties } from './palette'
    import { queryClient } from './query-client'
    import RouteLoading from './RouteLoading.svelte'
    import { signOut } from './router'
    import { theme } from './theme.svelte'
    import Button from './ui/Button.svelte'
    import ConfirmProvider from './ui/ConfirmProvider.svelte'
    import ConnectionStatus from './ui/ConnectionStatus.svelte'
    import Notifications from './ui/Notifications.svelte'

    $effect(() => logoutEvents.subscribe(signOut))
    $effect(() => {
        document.documentElement.lang = locale.language
        document.documentElement.dir = locale.direction
    })
    $effect(() => {
        const root = document.documentElement
        const scheme = theme.scheme
        root.dataset['colorScheme'] = scheme
        root.dataset['mantineColorScheme'] = scheme
        const variables = paletteProperties(scheme, theme.palettes[scheme])
        for (const [name, value] of Object.entries(variables)) root.style.setProperty(name, value)
        return () => {
            for (const name of Object.keys(variables)) root.style.removeProperty(name)
        }
    })
</script>

<QueryClientProvider client={queryClient}>
    <ConnectionStatus />
    <Notifications />
    {#if locale.ready}
        <svelte:boundary>
            <ConfirmProvider><Router /></ConfirmProvider>
            {#snippet failed(error, retry)}
                <main class="dashboard-content">
                    <h1>{locale.t('common.message.error')}</h1>
                    {#if error instanceof Error}
                        <p role="alert">{error.message}</p>
                    {/if}
                    <Button onclick={retry}>
                        {locale.t('common.action.try-again')}
                    </Button>
                </main>
            {/snippet}
        </svelte:boundary>
    {:else}
        <RouteLoading />
    {/if}
</QueryClientProvider>

<div class="safe-area-bottom" aria-hidden="true"></div>
