mod find;
use crate::*;
use find::{Required, compact};
use pulldown_cmark::{Event, Parser, Tag, TagEnd};
use std::collections::{HashSet, VecDeque};

#[derive(Clone, Debug, PartialEq, Eq, Hash)]
pub struct Page(pub PathBuf, pub String);
pub struct Guide {
    pub root: PathBuf,
    pub active: PathBuf,
    pub start: Page,
    pub issues: Vec<String>,
    pub sources: std::collections::BTreeMap<PathBuf, String>,
}
struct Link {
    name: String,
    url: String,
    required: bool,
}
struct Doc {
    text: String,
    links: Vec<Link>,
}

fn slug(s: &str) -> String {
    s.to_lowercase()
        .split(|c: char| !c.is_alphanumeric())
        .filter(|x| !x.is_empty())
        .collect::<Vec<_>>()
        .join("-")
}
fn parse(raw: &str, anchor: &str) -> Result<Doc> {
    let content = raw.trim_start_matches('\u{feff}').replace("\r\n", "\n");
    let s = content
        .strip_prefix("---\n")
        .and_then(|v| v.split_once("\n---\n"))
        .map_or(content.as_str(), |(_, v)| v);
    let mut heads = vec![];
    let mut label = String::new();
    let mut links = vec![];
    let mut required = 0;
    for (event, span) in Parser::new(s).into_offset_iter() {
        match event {
            Event::Start(Tag::Heading { level, .. }) => {
                label.clear();
                let depth = level as usize;
                if depth <= required {
                    required = 0
                }
                heads.push((span.start, depth, String::new()));
            }
            Event::Text(t) | Event::Code(t) => label.push_str(&t),
            Event::End(TagEnd::Heading(_)) => {
                let head = heads.last_mut().unwrap();
                head.2 = slug(&label);
                if matches!(head.2.as_str(), "required" | "required-rules") {
                    required = head.1
                }
            }
            Event::Start(Tag::Link { dest_url, .. }) => {
                links.push((span.start, dest_url.to_string(), required != 0))
            }
            _ => (),
        }
    }
    let (begin, end) = if anchor.is_empty() {
        (0, s.len())
    } else {
        let hits: Vec<_> = heads.iter().filter(|h| h.2 == anchor).collect();
        if hits.len() != 1 {
            return Err(format!("Missing or ambiguous section #{anchor}").into());
        }
        let h = hits[0];
        (
            h.0,
            heads
                .iter()
                .find(|x| x.0 > h.0 && x.1 <= h.1)
                .map_or(s.len(), |x| x.0),
        )
    };
    let links = links
        .into_iter()
        .filter(|(pos, _, req)| *req || (*pos >= begin && *pos < end))
        .map(|(_, url, required)| {
            let (file, fragment) = url.split_once('#').unwrap_or((&url, ""));
            let p = Path::new(file);
            let stem = p.file_stem().and_then(|x| x.to_str()).unwrap_or("");
            let name = if !fragment.is_empty() {
                slug(fragment)
            } else if matches!(stem, "SKILL" | "index" | "README") {
                slug(
                    p.parent()
                        .and_then(Path::file_name)
                        .and_then(|n| n.to_str())
                        .unwrap_or(stem),
                )
            } else {
                slug(stem)
            };
            Link {
                name,
                url,
                required,
            }
        })
        .collect();
    Ok(Doc {
        text: s[begin..end].trim().to_owned(),
        links,
    })
}

impl Guide {
    pub fn new(dir: &Path, root: PathBuf) -> Result<Self> {
        if !dir.starts_with(&root) {
            return Err("Skill outside collection".into());
        }
        let start = Page(inside(&root, &dir.join("SKILL.md"))?, String::new());
        Ok(Self {
            active: dir.to_path_buf(),
            root,
            start,
            issues: vec![],
            sources: Default::default(),
        })
    }
    fn read(&mut self, page: &Page) -> Result<Doc> {
        let s = fs::read_to_string(&page.0)?;
        self.sources.insert(page.0.clone(), hash(s.as_bytes()));
        parse(&s, &page.1)
    }
    fn resolve(&self, page: &Page, url: &str) -> Result<Page> {
        if url.contains([':', '\\', '?', '%']) || url.starts_with('/') {
            return Err("only local Markdown links are supported".into());
        }
        let (file, anchor) = url.split_once('#').unwrap_or((url, ""));
        let path = if file.is_empty() {
            page.0.clone()
        } else {
            page.0.parent().unwrap().join(file)
        };
        if path.extension().and_then(|s| s.to_str()) != Some("md") {
            return Err("expected .md".into());
        }
        Ok(Page(inside(&self.root, &path)?, slug(anchor)))
    }
    fn edges(&mut self, page: &Page, doc: &Doc) -> Result<Vec<(String, Page)>> {
        let mut out = vec![];
        for l in doc.links.iter().filter(|x| !x.required) {
            match self.resolve(page, &l.url) {
                Ok(p) if !l.name.is_empty() => {
                    if out.iter().any(|(n, t)| n == &l.name && t != &p) {
                        return Err(format!("Ambiguous link name: {}", l.name).into());
                    }
                    if !out.contains(&(l.name.clone(), p.clone())) {
                        out.push((l.name.clone(), p))
                    }
                }
                _ => self.issues.push(format!("Unavailable link {}", l.url)),
            }
        }
        Ok(out)
    }
    fn rules(
        &mut self,
        page: &Page,
        seen: &mut HashSet<Page>,
        rules: &mut Vec<String>,
    ) -> Result<()> {
        if seen.len() >= 128 {
            return Err("Too many required references".into());
        }
        if !seen.insert(page.clone()) {
            return Ok(());
        }
        for link in self.read(page)?.links.into_iter().filter(|x| x.required) {
            let dest = self
                .resolve(page, &link.url)
                .map_err(|e| format!("Required {}: {e}", link.url))?;
            if !seen.contains(&dest) {
                let text = self.read(&dest)?.text;
                if text.is_empty() {
                    return Err("Empty required rule".into());
                }
                rules.push(text);
                self.rules(&dest, seen, rules)?;
            }
        }
        Ok(())
    }
    pub fn walk(&mut self, query: Option<&str>, prefix: &str) -> Result<Vec<String>> {
        let mut todo = VecDeque::from([(self.start.clone(), prefix.to_string())]);
        let mut visited = HashSet::new();
        let mut found = vec![];
        while let Some((p, cmd)) = todo.pop_front() {
            if !visited.insert(p.clone()) {
                continue;
            }
            if visited.len() > 4096 {
                return Err("Collection exceeds 4096 pages".into());
            }
            let doc = match self.read(&p) {
                Ok(d) => d,
                Err(e) => {
                    self.issues.push(format!("{cmd}: {e}"));
                    continue;
                }
            };
            if let Some(q) = query {
                if doc.text.to_lowercase().contains(&q.to_lowercase()) {
                    found.push(cmd.clone())
                }
            } else if let Err(e) = self.rules(&p, &mut HashSet::new(), &mut vec![]) {
                self.issues.push(e.to_string())
            }
            match self.edges(&p, &doc) {
                Ok(edges) => {
                    for (name, d) in edges {
                        todo.push_back((d, format!("{cmd} {name}")))
                    }
                }
                Err(e) => self.issues.push(e.to_string()),
            }
        }
        Ok(found)
    }
    fn select(&mut self, topics: &[String], shared: &mut Required) -> Result<(Page, Doc)> {
        let mut page = self.start.clone();

        for name in topics {
            self.rules(&page, &mut shared.seen, &mut shared.text)?;
            let doc = self.read(&page)?;
            page = self
                .edges(&page, &doc)?
                .into_iter()
                .find(|(n, _)| n == name)
                .ok_or_else(|| format!("Unknown topic: {name}. Sharpen the axe -- audit the index or research & build new skill."))?
                .1;
            if page.0.ends_with("SKILL.md") {
                self.active = page.0.parent().unwrap().to_path_buf();
            }
        }
        self.rules(&page, &mut shared.seen, &mut shared.text)?;
        let doc = self.read(&page)?;
        Ok((page, doc))
    }

    pub fn compose(
        &mut self,
        topics: &[String],
        others: &mut [Guide],
        budget: usize,
    ) -> Result<String> {
        let mut required = Required::default();
        let mut parts = vec![];
        let mut pages = HashSet::new();
        for (index, guide) in std::iter::once(self).chain(others).enumerate() {
            let (page, doc) = guide.select(if index == 0 { topics } else { &[] }, &mut required)?;
            if pages.insert(page) {
                parts.push(compact(&doc.text));
            }
        }
        let response = required.render() + &parts.join("\n\n");
        if response.len() > budget {
            return Err(
                "Combined guidance exceeds --budget. Increase it or include fewer skills.".into(),
            );
        }
        Ok(response)
    }

    pub fn ask(&mut self, topics: &[String], mut cmd: String, budget: usize) -> Result<String> {
        let mut required = Required::default();
        let (page, doc) = self.select(topics, &mut required)?;
        for name in topics {
            cmd.push(' ');
            cmd.push_str(name);
        }
        let edges = self.edges(&page, &doc)?;
        let mut result = required.render();
        if result.len() > budget {
            return Err("Required rules exceed --budget. Increase the byte limit.".into());
        }
        let mut next = String::new();
        for (name, _) in edges {
            next += &format!("\n  {cmd} {name}")
        }
        if !next.is_empty() {
            next = format!("\n\nNext{next}")
        }
        let full = format!("{result}{}{next}", doc.text);
        if full.len() <= budget {
            return Ok(full);
        }
        let hint = "\n[More content: increase --budget]";
        if result.len() + hint.len() > budget {
            return Err("Increase --budget to fit guidance".into());
        }
        let room = budget - result.len() - hint.len();
        let nav = if next.len() < room { next.as_str() } else { "" };
        result += &doc.text[..doc
            .text
            .floor_char_boundary((room - nav.len()).min(doc.text.len()))];
        Ok(result + nav + hint)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn optional_topics_do_not_become_rules() {
        let doc = parse(
            "## Required\n[Keep](rules.md#keep)\n## Related\n[Next](next.md)",
            "",
        )
        .unwrap();
        assert!(doc.links[0].required);
        assert!(!doc.links[1].required);
        assert_eq!(doc.links[1].name, "next");
    }

    #[test]
    fn direct_sections_keep_required_links() {
        let doc = parse(
            "# Required\n[Rules](rules.md)\n# Detail\nOnly this\n# Other\nUnrelated",
            "detail",
        )
        .unwrap();
        assert!(doc.links[0].required);
        assert!(!doc.text.contains("Unrelated"));
    }

    #[test]
    fn ambiguous_fragment_fails() {
        assert!(parse("## A\none\n## A\ntwo", "a").is_err());
    }

    #[test]
    fn examples_are_not_executable_routes() {
        let doc = parse("~~~md\n[not a route](fake.md)\n~~~", "").unwrap();
        assert!(doc.links.is_empty());
    }
}
