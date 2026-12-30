export type Job = {
  Target?: string;
  EmptyOnly?: boolean;
  Incremental?: boolean;
  ProtectChanges?: boolean;
  ID: string;
  Name: string;
  Source: string;
  Store: string;
  Folder: string;
  Clock: string;
  Zone: string;
  Cycle: string;
  Missed: string;
  Revision: number;
  Every: number;
  Weekday: number;
  Retries: number;
  Delay: number;
  Days: number;
  Weeks: number;
  Months: number;
  Enabled: boolean;
  Notify: boolean;
  SystemNotify?: boolean;
  Always: boolean;
  Legacy: boolean;
  Next?: string;
};
export type Run = {
  ID: string;
  JobID: string;
  Name: string;
  Source: string;
  Trigger: string;
  Status: string;
  Message: string;
  Due: string;
  Next: string;
  Attempts: number;
  History: string[];
};
export type Archive = {
  Strategy?: string;
  Parent?: string;
  Depth?: number;
  ID: string;
  Kind: string;
  Name: string;
  At: string;
  DB: string;
  Bytes: number;
  Source: string;
  Store: string;
  Folder: string;
  JobID: string;
  Issue: string;
  Trash: boolean;
  Pinned: boolean;
  Unavailable?: boolean;
};
export type OperationsState = {
  Problems?: { ID: string; Name: string; Reason: string }[];
  Jobs: Job[];
  Runs: Run[];
  Locations: {
    ID: string;
    Name: string;
    Path: string;
    Offline: boolean;
    Free: number;
    Trash: number;
    Used: number;
  }[];
  Roots: string[];
  Configured: boolean;
  UGOS?: boolean;
  GrantsUnavailable?: boolean;
  Notices: {
    ID: string;
    Name: string;
    Message: string;
    Delivery: string;
    System?: boolean;
    Tries: number;
    At: string;
  }[];
  Cleanup: {
    Batch: string;
    Eligible: string[];
    Protected: Record<string, string>;
  };
  Files: Archive[];
  Sources: {
    ID: string;
    Name: string;
    Host: string;
    Port: number;
    DB: string;
    User: string;
    UUID: string;
    AllowOverwrite: boolean;
  }[];
  Zone: string;
};
export function stamp(s: string, zone = "Local") {
  if (!s || s.startsWith("0001")) return "—";
  return new Date(s).toLocaleString("zh-CN", {
    hour12: false,
    timeZone: zone === "Local" ? undefined : zone,
  });
}
export function amount(n: number) {
  if (!n) return "0 B";
  const i = Math.min(4, Math.floor(Math.log(n) / Math.log(1024)));
  return (
    (n / 1024 ** i).toFixed(i ? 1 : 0) + " " + ["B", "KB", "MB", "GB", "TB"][i]
  );
}
export function freshJob(): Job {
  return {
    ID: "",
    Name: "",
    Source: "",
    Store: "",
    Folder: "",
    Clock: "03:00",
    Zone: "Local",
    Cycle: "never",
    Missed: "latest",
    Revision: 0,
    Every: 6,
    Weekday: 1,
    Retries: 2,
    Delay: 5,
    Days: 0,
    Weeks: 0,
    Months: 0,
    Enabled: true,
    Notify: false,
    Always: false,
    Legacy: false,
  };
}
export function cycle(j: Job) {
  if (j.Cycle === "never") return "仅手动";
  return (
    (j.Cycle === "weekly"
      ? "每周" + "日一二三四五六"[j.Weekday]
      : j.Cycle === "daily"
        ? "每天"
        : "每 " + j.Every + " 小时") +
    " · " +
    j.Clock
  );
}

type Connection = OperationsState["Sources"][number];
export const instance = (d: Connection) =>
  JSON.stringify([d.UUID, d.Host, d.Port, d.User]);

// Keep the identifier stable when filtering the list or switching between schemas.
export function connectionNames(sources: Connection[]) {
  const names = new Map<string, Map<string, string>>();
  const result = new Map<string, string>();
  for (const d of sources) {
    const name = d.Name && d.Name !== d.Host ? d.Name : "未命名连接";
    const group = names.get(name) ?? new Map<string, string>();
    group.set(instance(d), name);
    names.set(name, group);
  }
  for (const group of names.values()) {
    let i = 0;
    for (const [key, name] of group)
      result.set(
        JSON.stringify([key, name]),
        group.size > 1 ? name + " · " + ++i : name,
      );
  }
  return (d: Connection) =>
    result.get(
      JSON.stringify([
        instance(d),
        d.Name && d.Name !== d.Host ? d.Name : "未命名连接",
      ]),
    ) || "未命名连接";
}
