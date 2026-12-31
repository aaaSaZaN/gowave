const sensitive =
    /password|passwd|secret|privatekey|presharedkey|shortids?|token|authorization|apikey|cookie|^key$|^id$|^uuid$|^clients$|^users$|^certificates?$/i

export function formatConfig(value: unknown, reveal = false): string {
    return JSON.stringify(
        value,
        (key: string, item: unknown) =>
            !reveal && sensitive.test(key.replaceAll(/[-_]/g, '')) ? '••••••' : item,
        2
    )
}
