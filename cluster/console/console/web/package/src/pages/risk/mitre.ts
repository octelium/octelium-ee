export const MAX_MITRE_TECHNIQUES = 16;

export const isMitreTechnique = (id: string) =>
  /^T[0-9]{4}(\.[0-9]{3})?$/.test(id);

export const mitreTechniqueURL = (id: string) =>
  `https://attack.mitre.org/techniques/${id.replace(".", "/")}/`;

export const parseMitreTechniques = (values: string[]) =>
  [...new Set(values.map((value) => value.trim().toUpperCase()))]
    .filter(isMitreTechnique)
    .slice(0, MAX_MITRE_TECHNIQUES);

export const mitreTechniqueIssues = (ids: string[]) => [
  ...(ids.every(isMitreTechnique)
    ? []
    : ["Use MITRE ATT&CK technique IDs such as T1110 or T1110.003"]),
  ...(new Set(ids).size === ids.length
    ? []
    : ["Use each MITRE ATT&CK technique only once"]),
  ...(ids.length <= MAX_MITRE_TECHNIQUES
    ? []
    : [`Use at most ${MAX_MITRE_TECHNIQUES} MITRE ATT&CK techniques`]),
];
