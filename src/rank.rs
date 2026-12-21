//! Shared deterministic ranking for local passages and skill metadata.
use super::*;
use std::{
    collections::BTreeSet,
    io::{BufRead, BufReader},
};

fn words(text: &str) -> Vec<String> {
    text.to_lowercase()
        .split(|c: char| !c.is_alphanumeric())
        .filter(|s| {
            !s.is_empty()
                && !matches!(
                    *s,
                    "a" | "an"
                        | "the"
                        | "in"
                        | "for"
                        | "to"
                        | "with"
                        | "and"
                        | "of"
                        | "on"
                        | "my"
                        | "how"
                        | "do"
                        | "i"
                )
        })
        .map(|s| {
            if s.len() > 3 && !s.ends_with("ss") {
                s.strip_suffix('s').unwrap_or(s).to_owned()
            } else {
                s.to_owned()
            }
        })
        .collect()
}

pub struct Query(Vec<String>);
impl Query {
    pub fn new(s: &str) -> Result<Self> {
        let words = words(s);
        if words.is_empty() {
            return Err("Provide at least one search term".into());
        }
        Ok(Self(words))
    }
    pub fn score(&self, title: &str, text: &str) -> usize {
        let title = words(title);
        let body = words(text);
        let exact = [&title, &body]
            .iter()
            .any(|line| line.windows(self.0.len()).any(|w| w == self.0));
        let mut score = if exact { 10000 } else { 0 };
        for term in &self.0 {
            if title.contains(term) {
                score += 12
            } else if body.contains(term) {
                score += 10
            }
        }
        score
    }
}

// Read only front matter. Do not follow links, traverse hidden directories,
// parse instructions or start any helper processes during discovery.
fn metadata(path: &Path) -> Option<(String, String)> {
    let mut lines = BufReader::new(fs::File::open(path).ok()?.take(16384)).lines();
    if lines.next()?.ok()?.trim_start_matches('\u{feff}').trim() != "---" {
        return None;
    }
    let mut name = String::new();
    let mut desc = String::new();
    let mut block = false;
    for line in lines {
        let line = line.ok()?;
        if line.trim_end() == "---" {
            if name.is_empty() {
                name = path.parent()?.file_name()?.to_str()?.to_owned()
            }
            return Some((name, desc));
        }
        if block && line.starts_with(' ') {
            desc.push(' ');
            desc.push_str(line.trim());
            continue;
        }
        block = false;
        if let Some((key, value)) = line.split_once(':') {
            let val = value.trim().trim_matches(['\'', '"']);
            match key {
                "name" => name = val.into(),
                "description" if matches!(val, ">" | "|" | ">-" | "|-") => block = true,
                "description" => desc = val.into(),
                _ => (),
            }
        }
    }
    None
}

pub fn list(items: impl Iterator<Item = String>, budget: usize) -> Result<String> {
    let mut out = String::new();
    for item in items.take(3) {
        if out.len() + item.len() + 1 > budget {
            break;
        }
        out += &item;
        out.push('\n');
    }
    if out.is_empty() {
        return Err("Increase --budget for ranked results".into());
    }
    Ok(out)
}

pub fn discover(text: &str, budget: usize) -> Result<String> {
    let q = Query::new(text)?;
    let mut roots = vec![PathBuf::from("skills")];
    for rel in [".agents/skills", ".claude/skills", ".codex/skills"] {
        roots.push(PathBuf::from(rel));
        if let Some(home) = env::home_dir() {
            roots.push(home.join(rel))
        }
    }
    let mut seen = BTreeSet::new();
    let mut hits = vec![];
    for root in roots {
        let Ok(dir) = root.canonicalize() else {
            continue;
        };
        let Ok(entries) = fs::read_dir(&root) else {
            continue;
        };
        let mut paths: Vec<_> = entries.flatten().map(|e| e.path()).collect();
        paths.sort();
        for path in paths {
            let Some(label) = path.to_str() else { continue };
            if label.chars().any(char::is_control)
                || path.file_name().unwrap().to_string_lossy().starts_with('.')
            {
                continue;
            }
            let Ok(folder) = path.canonicalize() else {
                continue;
            };
            if !folder.starts_with(&dir) || !folder.is_dir() || !seen.insert(folder.clone()) {
                continue;
            }
            let Ok(entry) = inside(&folder, &folder.join("SKILL.md")) else {
                continue;
            };
            let Some((name, desc)) = metadata(&entry) else {
                continue;
            };
            let score = q.score(&name, &desc);
            if score == 0 {
                continue;
            }
            let summary: String = format!("{name} — {desc}")
                .chars()
                .filter(|c| !c.is_control())
                .take(140)
                .collect();
            hits.push((std::cmp::Reverse(score), label.to_owned(), summary));
        }
    }
    if hits.is_empty() {
        return Err("No matching skill metadata. Check the index or sharpen the axe.".into());
    }
    hits.sort();
    list(
        hits.into_iter()
            .map(|(_, p, s)| format!("{s}\nevo ask {}", quote(&p))),
        budget,
    )
}
