/**
 * Reports whether an item matches what the user typed. Every word has to match:
 * one like "zone:us-east1" that property, any other one of them.
 */
export function matches(filter: string, properties: Record<string, string | undefined>): boolean {
  return filter
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((word) => {
      const colon = word.indexOf(":");
      const name = word.slice(0, Math.max(0, colon));
      if (name in properties) return (properties[name] ?? "").toLowerCase().includes(word.slice(colon + 1));
      return Object.values(properties).some((v) => v?.toLowerCase().includes(word));
    });
}
