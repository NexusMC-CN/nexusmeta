import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
export function publisher_fixture() {
  const root = new URL('./fixtures/publisher/', import.meta.url);
  const index = readFileSync(new URL('index.json', root));
  const id = JSON.parse(index).snapshotId;
  const manifest = readFileSync(new URL('manifest.json', root));
  const files = JSON.parse(manifest).files;
  const bodies = new Map(files.map((file, ordinal) => [file.path, readFileSync(new URL(`file-${ordinal}.json`, root))]));
  const plan_file = files.find(file => file.path.startsWith('installations/'));
  return { id, index, manifest, files, bodies, plan: JSON.parse(bodies.get(plan_file.path)), root: fileURLToPath(root) };
}

/** Compile honest wire values and reject unsafe consumers of nullable fields. */
export function nullable_wire_usage(package_name) {
  const { plan } = publisher_fixture();
  return `
    import type {InstallationPlan,ResourceReport,ResourceComponent} from '${package_name}';
    const published_plan: InstallationPlan = ${JSON.stringify(plan)};
    const nil_plan: InstallationPlan = {...published_plan, downloads:null, libraries:null, profiles:null, sources:null, diagnostics:null,
      installer:{format:'installer',minecraft:'1.21',version:'1',input_sha256:'',input_size:0,execution_required:false,processors:null,libraries:null,raw_profile:null}};
    const nil_report: ResourceReport = {schema_version:1,document_type:'resource_report',input_sha256:'',input_size:0,status:'unrecognized',components:null,descriptors:null,diagnostics:null};
    const nil_component: ResourceComponent = {game_id:'minecraft-java',kind:'mod',loader:'fabric',scope:'package',descriptor_path:'fabric.mod.json',descriptor_sha256:'',constraints:null,dependencies:null};
    const argument_count: number = (published_plan.launch.game_arguments ?? []).map(value=>value).length;
    const components = (nil_report.components ?? []).map(component=>component.id);
    const constraints = Object.entries(nil_component.constraints ?? {});
    // @ts-expect-error A real publisher can emit null game arguments.
    published_plan.launch.game_arguments.map(value=>value);
    // @ts-expect-error A real publisher can emit null JVM arguments.
    published_plan.launch.jvm_arguments.map(value=>value);
    // @ts-expect-error Public nil slices are not always arrays.
    nil_plan.downloads.map(value=>value);
    // @ts-expect-error Nested nil installer slices are not always arrays.
    nil_plan.installer!.processors.map(value=>value);
    // @ts-expect-error Report nil slices are not always arrays.
    nil_report.components.map(value=>value);
    // @ts-expect-error A nil constraints map can be null.
    Object.entries(nil_component.constraints);
  `;
}
