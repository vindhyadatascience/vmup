import { Options, Select, Text, useLoad, useSettled } from "./form";
import { App } from "./service";

interface Props {
  project: string;
  region: string;
  zone: string;
  onChange: (region: string, zone: string) => void;
}

/** Region and zone, chosen from those the project can use, or typed if they cannot be read. */
export default function ZoneFields({ project, region, zone, onChange }: Props) {
  const settled = useSettled(project.trim());
  const zones = useLoad(settled || null, () => App.Zones(settled));
  const byRegion = zones.value ?? {};
  const regions = Object.keys(byRegion).sort();

  if (zones.loading || regions.length === 0) {
    return (
      <div className="columns">
        <Text label="Region" value={region} required onChange={(r) => onChange(r, zone)} hint={zones.loading ? "Loading regions…" : undefined} />
        <Text
          label="Zone"
          value={zone}
          required
          onChange={(z) => onChange(region, z)}
          hint={zones.error && `The zones of this project could not be read: ${zones.error}`}
        />
      </div>
    );
  }
  const inRegion = byRegion[region] ?? [];
  return (
    <div className="columns">
      <Select
        label="Region"
        value={region}
        required
        onChange={(r) => {
          // Stay in the zone of the same letter if there is one.
          const next = byRegion[r] ?? [];
          const same = r + zone.slice(zone.lastIndexOf("-"));
          onChange(r, next.includes(same) ? same : (next[0] ?? ""));
        }}
      >
        {!regions.includes(region) && <option value={region}>{region}</option>}
        <Options values={regions} />
      </Select>
      <Select label="Zone" value={zone} required onChange={(z) => onChange(region, z)}>
        {!inRegion.includes(zone) && <option value={zone}>{zone}</option>}
        <Options values={inRegion} />
      </Select>
    </div>
  );
}
