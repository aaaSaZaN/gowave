<script lang="ts">
    import { createMutation } from '@tanstack/svelte-query'
    import { locale } from '../i18n.svelte'
    import EntityFormDialog from './EntityFormDialog.svelte'
    import { fieldError } from './field-error'
    import TextInput from './TextInput.svelte'

    let {
        currentName,
        maxlength = 30,
        rename,
        close
    }: {
        currentName: string
        maxlength?: number
        rename: (name: string) => Promise<void>
        close: () => void
    } = $props()

    const t = $derived(locale.t)
    let name = $state('')
    const update = createMutation(() => ({ mutationFn: rename, onSuccess: close }))
</script>

<EntityFormDialog
    mode="name"
    pending={update.isPending}
    disabled={!name.trim()}
    submit={() => update.mutate(name.trim())}
    {close}
>
    <TextInput
        name="name"
        label={t('common.field.name')}
        placeholder={currentName}
        bind:value={name}
        required
        {maxlength}
        data-autofocus
        disabled={update.isPending}
        error={fieldError(update.error)}
    />
</EntityFormDialog>
