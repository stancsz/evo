use super::*;
use std::cmp::Reverse;

#[derive(Default)]
pub(super) struct Required {
    pub seen: HashSet<Page>,
    pub text: Vec<String>,
}
impl Required {
    pub fn render(&self) -> String {
        self.text
            .iter()
            .map(|x| format!("Required\n{x}\n\n"))
            .collect()
    }
}

// Each plain heading starts a passage. Keep a link-only Required section
// out of composed replies once its linked constraints have been rendered.
fn passages(text: &str) -> Vec<&str> {
    let mut cuts = vec![0];
    for (event, span) in Parser::new(text).into_offset_iter() {
        if matches!(event, Event::Start(Tag::Heading { .. })) {
            cuts.push(span.start)
        }
    }
    cuts.push(text.len());
    cuts.windows(2)
        .map(|w| text[w[0]..w[1]].trim())
        .filter(|s| !s.is_empty())
        .collect()
}
fn rules_only(section: &str) -> bool {
    let Some((heading, body)) = section.split_once('\n') else {
        return false;
    };
    if !matches!(slug(heading).as_str(), "required" | "required-rules") {
        return false;
    }
    let mut link = false;
    let mut any = false;
    for e in Parser::new(body) {
        match e {
            Event::Start(Tag::Link { .. }) => {
                link = true;
                any = true
            }
            Event::End(TagEnd::Link) => link = false,
            Event::Start(Tag::Paragraph | Tag::Item | Tag::List(_))
            | Event::End(_)
            | Event::SoftBreak => (),
            _ if link => (),
            _ => return false,
        }
    }
    any
}
pub(super) fn compact(text: &str) -> String {
    if !text.to_lowercase().contains("required") {
        return text.into();
    }
    passages(text)
        .into_iter()
        .filter(|s| !rules_only(s))
        .collect::<Vec<_>>()
        .join("\n\n")
}

impl Guide {
    pub fn find(&mut self, text: &str, prefix: &str, budget: usize) -> Result<String> {
        let query = rank::Query::new(text)?;
        let mut queue = VecDeque::from([(self.start.clone(), Vec::<String>::new())]);
        let mut visited = HashSet::new();
        let mut hits = vec![];
        let mut matched = HashSet::new();
        while let Some((page, route)) = queue.pop_front() {
            if !visited.insert(page.clone()) {
                continue;
            }
            if visited.len() > 4096 {
                return Err("Collection exceeds 4096 pages".into());
            }
            let doc = match self.read(&page) {
                Ok(d) => d,
                Err(err) if !route.is_empty() => {
                    self.issues.push(format!("{}: {err}", route.join(" ")));
                    continue;
                }
                Err(err) => return Err(err),
            };
            let mut best = 0;
            let mut selected = Vec::new();
            for piece in passages(&doc.text) {
                if rules_only(piece) {
                    continue;
                }
                let (title, body) = piece.split_once('\n').unwrap_or((piece, ""));
                // Rank each section independently so sibling details stay out of the reply.
                let score = query.score(title, body);
                if score > best {
                    selected.clear();
                    best = score
                }
                if score == best && score > 0 {
                    selected.push(piece)
                }
            }
            if best > 0 {
                let passage = if selected.len() == 1 && selected[0].contains('\n') {
                    selected[0].to_owned()
                } else {
                    doc.text.clone()
                };
                if matched.insert((page.0.clone(), hash(passage.as_bytes()))) {
                    hits.push((Reverse(best), route.clone(), passage));
                }
            }
            for (name, target) in self.edges(&page, &doc)? {
                let mut next = route.clone();
                next.push(name);
                queue.push_back((target, next));
            }
        }
        hits.sort();
        let Some((Reverse(top), route, body)) = hits.first() else {
            return Err(format!(
                "No local match. To expand, try evo ask --discover {}",
                quote(text)
            )
            .into());
        };
        let command = |r: &[String]| format!("{prefix} {}", r.join(" ")).trim_end().to_owned();
        // One extra weak term or title bonus alone cannot settle a partial match.
        if hits
            .get(1)
            .is_some_and(|(Reverse(n), _, _)| n == top || (*top < 10000 && top - n <= 12))
        {
            return rank::list(hits.iter().map(|(_, r, _)| command(r)), budget);
        }
        let mut required = Required::default();
        self.select(route, &mut required)?;
        let out = format!("Source: {}\n{}{}", command(route), required.render(), body);
        if out.len() > budget {
            return Err("Matching guidance exceeds --budget. Increase the byte limit.".into());
        }
        Ok(out)
    }
}
