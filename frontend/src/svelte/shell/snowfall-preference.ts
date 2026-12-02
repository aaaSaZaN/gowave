export const SNOWFALL_KEY = 'gowave-snowfall'

export function readSnowfallPreference(
    date = new Date(),
    storage?: Pick<Storage, 'getItem'>
): boolean {
    try {
        const saved = (storage ?? localStorage).getItem(SNOWFALL_KEY)
        if (saved === 'true' || saved === 'false') return saved === 'true'
    } catch {
        // Use the seasonal default when browser storage is unavailable.
    }

    const month = date.getMonth()
    return month === 11 || month < 2
}
