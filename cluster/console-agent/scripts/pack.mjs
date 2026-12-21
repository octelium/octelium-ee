import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("..", import.meta.url));
const destination = path.resolve(process.argv[2] || process.cwd());
const directory = fs.mkdtempSync(path.join(os.tmpdir(), "console-agent-pack-"));

try {
  const pkg = JSON.parse(
    fs.readFileSync(path.join(root, "package.json"), "utf8"),
  );
  const overrides = pkg.overrides;
  pkg.bundleDependencies = Object.keys(overrides);
  delete pkg.overrides;
  delete pkg.devDependencies;
  for (const name of ["dist", "apis", "LICENSE", "README.md"]) {
    fs.cpSync(path.join(root, name), path.join(directory, name), {
      recursive: true,
      verbatimSymlinks: true,
    });
  }
  for (const [name, versions] of Object.entries(overrides)) {
    fs.cpSync(
      path.join(root, "node_modules", name),
      path.join(directory, "node_modules", name),
      { recursive: true, verbatimSymlinks: true },
    );
    const file = path.join(directory, "node_modules", name, "package.json");
    const dependency = JSON.parse(fs.readFileSync(file, "utf8"));
    Object.assign(dependency.dependencies, versions);
    fs.writeFileSync(file, `${JSON.stringify(dependency, null, 2)}\n`);
    for (const [child, version] of Object.entries(dependency.dependencies)) {
      pkg.dependencies[child] ??= version;
    }
  }
  fs.writeFileSync(
    path.join(directory, "package.json"),
    `${JSON.stringify(pkg, null, 2)}\n`,
  );
  process.stdout.write(
    execFileSync("npm", ["pack", "--json", "--pack-destination", destination], {
      cwd: directory,
      encoding: "utf8",
      timeout: 120000,
      maxBuffer: 10 * 1024 * 1024,
    }),
  );
} finally {
  fs.rmSync(directory, { recursive: true, force: true });
}
