export const dateTime = (iso: string) => new Date(iso).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' })
export const clock = (date: Date) => date.toLocaleTimeString('en-GB')
