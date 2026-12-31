<script lang="ts">
    import {
        CreateExternalSquadCommand,
        CreateInternalSquadCommand
    } from '@remnawave/backend-contract'
    import { createMutation } from '@tanstack/svelte-query'
    import { submitCommand } from '../commands'
    import { locale } from '../i18n.svelte'
    import { queryClient } from '../query-client'
    import EntityFormDialog from './EntityFormDialog.svelte'
    import TextInput from './TextInput.svelte'

    let {
        kind,
        close,
        oncreated
    }: {
        kind: 'internal' | 'external'
        close: () => void
        oncreated: (uuid: string) => void
    } = $props()
    let name = $state('')
    const t = $derived(locale.t)
    const parsed = $derived(
        kind === 'internal'
            ? CreateInternalSquadCommand.RequestBodySchema.safeParse({
                  name: name.trim(),
                  inbounds: []
              })
            : CreateExternalSquadCommand.RequestBodySchema.safeParse({ name: name.trim() })
    )
    const create = createMutation(() => ({
        mutationFn: async () => {
            const created =
                kind === 'internal'
                    ? await submitCommand(CreateInternalSquadCommand, {
                          name: name.trim(),
                          inbounds: []
                      })
                    : await submitCommand(CreateExternalSquadCommand, { name: name.trim() })
            return created.uuid
        },
        onSuccess: async (uuid) => {
            await queryClient.invalidateQueries({
                queryKey: [kind === 'internal' ? 'internalSquads' : 'externalSquads']
            })
            close()
            oncreated(uuid)
        }
    }))
</script>

<EntityFormDialog
    mode="create"
    pending={create.isPending}
    disabled={!parsed.success}
    submit={() => create.mutate()}
    {close}
>
    <TextInput
        label={kind === 'internal'
            ? t('internal-squad-header-action-buttons.feature.squad-name')
            : t('header-action-buttons.feature.external-squad-name')}
        name="name"
        bind:value={name}
        required
        maxlength={30}
        data-autofocus
        disabled={create.isPending}
        placeholder={kind === 'internal'
            ? t('internal-squad-header-action-buttons.feature.enter-squad-name')
            : 'My Awesome Squad'}
        error={name && !parsed.success ? parsed.error.issues[0]?.message : create.error?.message}
    />
</EntityFormDialog>
