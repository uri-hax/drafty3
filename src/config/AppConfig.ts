import allDatasets from "../../datasets.json";

// datasets are defined once in the repo root datasets.json, shared with the backend and cron jobs
type DatasetConfig = {
  label: string;
  enabled: boolean;
  csv: string;
  yaml: string;
  editHistory?: string;
  issueRepo?: string; // the GitHub repo its flags become issues in; read by the backend
};

export const datasets: Record<string, DatasetConfig> = Object.fromEntries(
  Object.entries(allDatasets as Record<string, DatasetConfig>).filter(([, ds]) => ds.enabled)
);

export const datasetFiles: Record<string, { csv: string; yaml: string; }> = Object.fromEntries(
  Object.entries(datasets).map(([name, ds]) => [name, { csv: ds.csv, yaml: ds.yaml }])
);

export const datasetLabels: Record<string, string> = Object.fromEntries(
  Object.entries(datasets).map(([name, ds]) => [name, ds.label])
);

export const editFiles: Record<string, string> = Object.fromEntries(
  Object.entries(datasets)
    .filter(([, ds]) => ds.editHistory)
    .map(([name, ds]) => [name, ds.editHistory as string])
);
