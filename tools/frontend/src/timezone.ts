// Format absolute timestamps in the panel timezone, including when the
// administrator is travelling. Older browsers may lack a recently added zone.
export const timeZone = (() => {
  const zone = document.body.dataset.timezone || 'UTC'
  try {
    new Intl.DateTimeFormat(undefined, { timeZone: zone })
    return zone
  } catch {
    document.body.dataset.timezone = 'UTC'
    return 'UTC'
  }
})()
