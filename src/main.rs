mod guide;
mod rank;
use guide::Guide;
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use std::{
    env, fs,
    io::{Read, Write},
    path::{Path, PathBuf},
    process::{Command, Stdio},
};
type Result<T> = std::result::Result<T, Box<dyn std::error::Error>>;
fn hash(bytes: &[u8]) -> String {
    format!("{:x}", Sha256::digest(bytes))
}
fn inside(root: &Path, path: &Path) -> Result<PathBuf> {
    let p = path.canonicalize()?;
    if !p.starts_with(root) || !p.is_file() {
        return Err("File outside collection or missing".into());
    }
    Ok(p)
}
fn option(args: &mut Vec<String>, name: &str) -> Result<Option<String>> {
    if let Some(i) = args.iter().position(|a| a == name) {
        args.remove(i);
        if i == args.len() {
            return Err(format!("Missing value for {name}").into());
        }
        return Ok(Some(args.remove(i)));
    }
    Ok(None)
}
fn flag(args: &mut Vec<String>, name: &str) -> bool {
    if let Some(i) = args.iter().position(|a| a == name) {
        args.remove(i);
        true
    } else {
        false
    }
}
const HELP: &str = "evo ask PATH [TOPIC ...] [--search TEXT | --find TEXT | --include PATH ...] [--budget BYTES] [--root COLLECTION]
evo ask --discover TEXT [--budget BYTES]
evo verify PATH --trust [--root COLLECTION]  (JSON case on stdin)
evo lesson PATH --lookup | --record --trust  (explicit EVO_HOME, JSON on stdin)
evo learn PATH [--audit | --reject ID | --propose ID | --draft NAME | --link FILE | --feedback miss|helpful --run ID] [--root COLLECTION]
See README.md for the local review workflow.";
fn main() {
    if let Err(e) = run() {
        eprintln!("evo: {e}");
        std::process::exit(1)
    }
}
fn quote(s: &str) -> String {
    if s.chars()
        .all(|c| c.is_ascii_alphanumeric() || "/\\:-_.".contains(c))
    {
        return s.into();
    }
    format!("'{}'", s.replace('\'', "''"))
}
fn run() -> Result<()> {
    let mut a: Vec<_> = env::args().skip(1).collect();
    if a.is_empty() || matches!(a[0].as_str(), "--help" | "-h") {
        println!("{HELP}");
        return Ok(());
    }
    let op = a.remove(0);
    if !matches!(op.as_str(), "ask" | "verify" | "learn" | "lesson") || a.is_empty() {
        return Err(HELP.into());
    }
    if op == "ask" && a[0] == "--discover" {
        let budget = option(&mut a, "--budget")?
            .as_deref()
            .unwrap_or("4096")
            .parse()?;
        if a.len() != 2 {
            return Err(HELP.into());
        }
        print!("{}", rank::discover(&a[1], budget)?);
        return Ok(());
    }
    let path = a.remove(0);
    let dir = Path::new(&path).canonicalize()?;
    let collection = option(&mut a, "--root")?;
    let root = match &collection {
        Some(r) => Path::new(r).canonicalize()?,
        None => dir.clone(),
    };
    let mut guide = Guide::new(&dir, root)?;
    let home = env::var_os("EVO_HOME")
        .map(PathBuf::from)
        .or_else(|| env::home_dir().map(|d| d.join(".evo")))
        .ok_or("Set EVO_HOME")?;
    let state = home.join(hash(dir.to_string_lossy().as_bytes()));
    let check = dir.join("scripts/verify.py");
    if op == "ask" {
        let budget: usize = option(&mut a, "--budget")?
            .as_deref()
            .unwrap_or("4096")
            .parse()?;
        let search = option(&mut a, "--search")?;
        let find = option(&mut a, "--find")?;
        let mut others = vec![];
        while let Some(p) = option(&mut a, "--include")? {
            let other = Path::new(&p).canonicalize()?;
            let boundary = if collection.is_some() {
                guide.root.clone()
            } else {
                other.clone()
            };
            others.push(Guide::new(&other, boundary)?)
        }
        if search.is_some() as u8 + find.is_some() as u8 + (!others.is_empty()) as u8 > 1 {
            return Err(HELP.into());
        }
        let mut prefix = format!("evo ask {}", quote(&path));
        if let Some(r) = collection {
            prefix += &format!(" --root {}", quote(&r))
        }
        if let Some(q) = search {
            if !a.is_empty() || q.trim().is_empty() {
                return Err(HELP.into());
            }
            let hits = guide.walk(Some(&q), &prefix)?;
            if hits.is_empty() {
                return Err("No matching linked guidance. Sharpen the axe -- research & build new skill. Audit the index with evo learn PATH --audit first.".into());
            }
            let mut out = String::new();
            for hit in hits {
                if out.len() + hit.len() + 1 > budget {
                    break;
                }
                out += &hit;
                out.push('\n')
            }
            if out.is_empty() {
                return Err("Increase --budget for search results".into());
            }
            print!("{out}");
            return Ok(());
        }
        let mut out = if let Some(q) = find {
            if !a.is_empty() {
                return Err(HELP.into());
            }
            let result = guide.find(&q, &prefix, budget)?;
            if !result.starts_with("Source: ") {
                print!("{result}");
                return Ok(());
            }
            result
        } else if others.is_empty() {
            guide.ask(&a, prefix, budget)?
        } else {
            guide.compose(&a, &mut others, budget)?
        };
        let mut covered = std::collections::HashSet::new();
        for guide in std::iter::once(&guide).chain(&others) {
            if !covered.insert(&guide.active) {
                continue;
            }
            let state = home.join(hash(guide.active.to_string_lossy().as_bytes()));
            for issue in &guide.issues {
                eprintln!("{issue}")
            }
            // Never spawn Python or trust executable instructions from the evidence store.
            if let Ok(data) = fs::read(state.join("mobile.json")) {
                let entries: Vec<Value> = serde_json::from_slice(&data).unwrap_or_default();
                for note in entries {
                    let Some(files) = note["files"].as_object() else {
                        continue;
                    };
                    if files.is_empty()
                        || !files
                            .contains_key(guide.active.join("SKILL.md").to_string_lossy().as_ref())
                        || !files.iter().all(|(key, digest)| {
                            inside(&guide.root, Path::new(key))
                                .ok()
                                .and_then(|p| fs::read(p).ok())
                                .is_some_and(|v| hash(&v) == *digest)
                        })
                    {
                        continue;
                    }
                    if note["grey"] == true {
                        eprintln!(
                            "GREY: repeated misses. Review recycling with evo learn --audit."
                        );
                        continue;
                    }
                    if let Some(msg) = note["lesson"].as_str() {
                        let label = if others.is_empty() {
                            String::new()
                        } else {
                            format!(
                                " for {}",
                                guide
                                    .active
                                    .file_name()
                                    .unwrap_or_default()
                                    .to_string_lossy()
                            )
                        };
                        let line =
                            format!("\n\nMobile advice{label} (stable rules take priority): {msg}");
                        if out.len() + line.len() <= budget {
                            out += &line
                        }
                    }
                }
            }
        }
        print!("{out}");
        if out.len() < budget {
            println!()
        }
        return Ok(());
    }
    let trust = flag(&mut a, "--trust");
    if op == "lesson" {
        let scoped = env::var_os("EVO_HOME").is_some_and(|p| Path::new(&p).is_absolute());
        if !scoped || !(a == ["--lookup"] && !trust || a == ["--record"] && trust) {
            return Err("Set absolute project EVO_HOME. Use --lookup or --record --trust".into());
        }
    }
    if op == "verify" && (!trust || !a.is_empty()) {
        return Err("Verification runs local Python. Review the script, then use --trust.".into());
    }
    guide.walk(None, "evo ask")?;
    if matches!(op.as_str(), "verify" | "lesson") && !guide.issues.is_empty() {
        return Err(guide.issues.join("; ").into());
    }
    if check.exists() || matches!(op.as_str(), "verify" | "lesson") {
        let file = inside(&dir, &check)?;
        guide.sources.insert(file.clone(), hash(&fs::read(file)?));
    }
    let cases = dir.join("scripts/cases.json");
    if cases.exists() {
        let file = inside(&dir, &cases)?;
        guide.sources.insert(file.clone(), hash(&fs::read(file)?));
    }
    let mut raw = String::new();
    if matches!(op.as_str(), "verify" | "lesson") || a.iter().any(|x| x == "--draft") {
        std::io::stdin().take(1048577).read_to_string(&mut raw)?;
        if raw.len() > 1048576 {
            return Err("Input exceeds 1 MiB".into());
        }
    }
    let payload = if raw.is_empty() {
        Value::Null
    } else {
        serde_json::from_str(&raw)?
    };
    let request = json!({"skill":dir,"state":state,"files":guide.sources,"issues":guide.issues,"payload":payload});
    let scripts = env::var_os("EVO_SCRIPTS")
        .map(PathBuf::from)
        .unwrap_or_else(|| {
            let source = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("skills/evo/scripts");
            if source.is_dir() {
                return source;
            }
            env::home_dir()
                .unwrap_or_default()
                .join(".agents/skills/evo/scripts")
        });
    if !scripts.is_absolute() || !scripts.join(format!("evo_{op}.py")).is_file() {
        return Err("Set EVO_SCRIPTS to the absolute trusted Evo wrapper directory".into());
    }
    let mut child = Command::new(env::var_os("EVO_PYTHON").unwrap_or_else(|| "python".into()))
        .args(["-I", "-B", "-X", "utf8"])
        .arg(scripts.join(format!("evo_{op}.py")))
        .args(a)
        .stdin(Stdio::piped())
        .spawn()?;
    child
        .stdin
        .take()
        .unwrap()
        .write_all(&serde_json::to_vec(&request)?)?;
    if !child.wait()?.success() {
        return Err(format!("{op} failed").into());
    }
    Ok(())
}
