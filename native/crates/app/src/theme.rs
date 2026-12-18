//! The app's design system, as desktop/src/renderer/styles.css writes it down
//! for the Electron app: every colour the app paints is a role here (text from
//! title to ghost, surfaces, lines, wells, the brand's ramp and the status
//! hues), each with its value in AgentBox's dark, light, Dracula and Deep Ocean
//! looks, and
//! the type scale, radii, shadows and fonts beside them. Nothing outside this
//! module writes a colour down.
//!
//! Which look is worn is the daemon's appearance setting (GET /v1/theme),
//! applied by `apply`; a followed host theme, Dracula or Deep Ocean also brings an accent
//! (and a window colour), from which the brand's ramp is derived exactly as
//! lib/theme.ts's `palette` derives it. Every role function reads the palette
//! worn now, so a window refresh repaints in it.
// The palette is styles.css's whole: a role nothing draws in yet stays, so
// the next screen asks for it by name instead of writing a colour.
#![allow(dead_code)]

use std::sync::RwLock;

use gpui::prelude::FluentBuilder as _;
use gpui::{App, BoxShadow, Hsla, Pixels, SharedString, Window, point, px, rgba};

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Look {
    Dark,
    Light,
    Dracula,
    DeepOcean,
}

/// Palette is one look's colours, each 0xRRGGBBAA. The names are styles.css's
/// roles without their `--ab-` prefix.
#[derive(Clone, Copy, PartialEq, Debug)]
pub struct Palette {
    pub look: Look,
    pub brand: [u32; 7], // 100 … 700
    pub on_brand: u32,
    pub ink: u32,
    pub wash_near: u32,
    pub wash_far: u32,
    pub selection: u32,
    pub brand_mid: u32,
    pub brand_deep: u32,
    pub brand_far: u32,

    pub title: u32,
    pub primary: u32,
    pub secondary: u32,
    pub tertiary: u32,
    pub muted: u32,
    pub subtle: u32,
    pub faint: u32,
    pub ghost: u32,

    pub surface_faint: u32,
    pub surface: u32,
    pub surface_raised: u32,
    pub surface_strong: u32,
    pub surface_vivid: u32,

    pub line_faint: u32,
    pub line: u32,
    pub line_strong: u32,
    pub line_vivid: u32,
    pub line_heavy: u32,

    pub rail: u32,
    pub sunken: u32,
    pub well: u32,
    pub overlay: u32,
    pub modal: u32,
    pub scrim: u32,
    pub gloss: u32,

    pub chat: u32,
    pub composer: u32,
    pub stage: u32,
    pub attached_warning: u32,
    pub attached_danger: u32,
    pub attached_neutral: u32,
    pub panel_top: u32,
    pub panel_bottom: u32,
    pub panel_edge: u32,
    pub shadow_deep: u32,
    pub shadow_soft: u32,

    pub inverted: u32,
    pub inverted_hover: u32,
    pub on_inverted: u32,
    pub on_bright: u32,

    pub emerald: [u32; 3], // 200, 300, 400
    pub amber: [u32; 5],   // 50, 100, 200, 300, 400
    pub rose: [u32; 4],    // 100 … 400
    pub sky: [u32; 4],     // 50, 200, 300, 400
    pub violet: [u32; 2],  // 300, 400
}

const fn op(rgb: u32) -> u32 {
    (rgb << 8) | 0xff
}
const fn a(rgb: u32, alpha: f32) -> u32 {
    (rgb << 8) | ((alpha * 255.0 + 0.5) as u32 & 0xff)
}

mod tokens;
#[allow(unused_imports)]
pub use tokens::{DARK, LIGHT, radius, space, text};

/// DRACULA is AgentBox's dark with Dracula's backgrounds, text and hues; its
/// accent and window come through `apply` like a followed theme's.
pub const DRACULA: Palette = Palette {
    look: Look::Dracula,
    chat: op(0x282a36),
    composer: op(0x343746),
    stage: op(0x21222c),
    attached_neutral: op(0x21222c),
    overlay: a(0x21222c, 0.97),
    modal: a(0x21222c, 0.97),

    title: op(0xffffff),
    primary: op(0xf8f8f2),
    secondary: op(0xecece6),
    tertiary: op(0xd8d8d2),
    muted: op(0xadb5cb),
    subtle: op(0x99a3cc),
    faint: op(0x8c97c2),
    ghost: op(0x44475a),

    inverted: op(0xf8f8f2),
    on_inverted: op(0x282a36),

    emerald: [op(0x8afba5), op(0x50fa7b), op(0x50fa7b)],
    amber: [
        op(0xfffbeb),
        op(0xfef3c7),
        op(0xf1fa8c),
        op(0xf1fa8c),
        op(0xffb86c),
    ],
    rose: [op(0xffe4e6), op(0xff9a9a), op(0xff6e6e), op(0xff5555)],
    sky: [op(0xf0f9ff), op(0xa4ffff), op(0x8be9fd), op(0x8be9fd)],
    violet: [op(0xd6acff), op(0xbd93f9)],
    ..DARK
};

/// DEEP_OCEAN is AgentBox's dark with Material Theme's Ocean High Contrast
/// (Deep Ocean) backgrounds, text and hues — styles.css's
/// data-appearance="deep-ocean" block; its teal accent and window come
/// through `apply` like Dracula's. The side columns are the window with no
/// tint, and code sits in its #090b10: the high-contrast variant's panels.
pub const DEEP_OCEAN: Palette = Palette {
    look: Look::DeepOcean,
    chat: op(0x0f111a),
    composer: op(0x1a1c25),
    stage: op(0x090b10),
    attached_neutral: op(0x090b10),
    overlay: a(0x090b10, 0.97),
    modal: a(0x090b10, 0.97),
    rail: 0x00000000,
    well: op(0x090b10),

    title: op(0xeeffff),
    primary: op(0xbabed8),
    secondary: op(0xb0b4cc),
    tertiary: op(0xa0a5bc),
    muted: op(0x8f93a2),
    // Lifted from Material's comment grey (#464b5d, 2.2:1) to 4.5:1.
    subtle: op(0x878da9),
    faint: op(0x7f87a5),
    ghost: op(0x3b3f51),

    inverted: op(0xeeffff),
    on_inverted: op(0x0f111a),

    emerald: [op(0xddf4bd), op(0xc3e88d), op(0xc3e88d)],
    amber: [
        op(0xfffbeb),
        op(0xfef3c7),
        op(0xffdfa3),
        op(0xffcb6b),
        op(0xf78c6c),
    ],
    rose: [op(0xffe4e6), op(0xff9cac), op(0xf07178), op(0xff5370)],
    sky: [op(0xf0f9ff), op(0xb2ccd6), op(0x89ddff), op(0x82aaff)],
    violet: [op(0xddb8f2), op(0xc792ea)],
    ..DARK
};

/// Deep Ocean's hues, in the same roles as Dracula's below (styles.css's
/// --ab-d-* under data-appearance="deep-ocean").
pub mod deep_ocean {
    pub const PURPLE: u32 = 0xc792ea;
    pub const PINK: u32 = 0xf07178;
    pub const GREEN: u32 = 0xc3e88d;
    pub const CYAN: u32 = 0x82aaff;
    pub const ORANGE: u32 = 0xf78c6c;
    pub const YELLOW: u32 = 0xffcb6b;
    pub const RED: u32 = 0xff5370;
}

/// Dracula's other hues, which its menus wear a hue per place.
pub mod dracula {
    pub const PURPLE: u32 = 0xbd93f9;
    pub const PINK: u32 = 0xff79c6;
    pub const GREEN: u32 = 0x50fa7b;
    pub const CYAN: u32 = 0x8be9fd;
    pub const ORANGE: u32 = 0xffb86c;
    pub const YELLOW: u32 = 0xf1fa8c;
    pub const RED: u32 = 0xff5555;
}

static WORN: RwLock<Palette> = RwLock::new(DARK);

fn worn() -> Palette {
    *WORN.read().unwrap_or_else(|e| e.into_inner())
}

fn c(v: u32) -> Hsla {
    rgba(v).into()
}

pub fn look() -> Look {
    worn().look
}

/// look_of is the look a theme status asks for, as lib/theme.ts's lookOf:
/// Dracula or Deep Ocean when picked, light when picked or when following a light theme,
/// dark otherwise — following with nothing to follow included.
pub fn look_of(theme: &agentbox_api::Theme) -> Look {
    match theme.appearance.as_str() {
        "dracula" => Look::Dracula,
        "deep-ocean" => Look::DeepOcean,
        "light" => Look::Light,
        "follow" if theme.available && theme.mode == "light" => Look::Light,
        _ => Look::Dark,
    }
}

/// palette_of is the palette a theme status resolves to: the look's own, with
/// the brand's ramp, the window and the washes derived from the theme's accent
/// when it is worn (lib/theme.ts's palette, step for step).
pub fn palette_of(theme: &agentbox_api::Theme) -> Palette {
    let base = match look_of(theme) {
        Look::Dark => DARK,
        Look::Light => LIGHT,
        Look::Dracula => DRACULA,
        Look::DeepOcean => DEEP_OCEAN,
    };
    let worn = matches!(theme.appearance.as_str(), "dracula" | "deep-ocean")
        || (theme.appearance == "follow" && theme.available);
    let Some(accent) = worn.then(|| parse_hex(&theme.accent)).flatten() else {
        return base;
    };
    let accent = Rgb::from(accent);
    let light = theme.mode == "light";
    let ground = parse_hex(&theme.background)
        .map(|b| Rgb::from(b).mix(if light { WHITE } else { BLACK }, 0.35));
    let behind = ground.unwrap_or(if light {
        Rgb(0xff, 0xff, 0xff)
    } else {
        Rgb(0x0e, 0x0e, 0x10)
    });
    let text = if light { BLACK } else { WHITE };
    let shade = |amount: f32| op(accent.mix(text, amount).readable(behind, text).hex());
    let on_white = WHITE.contrast(accent);
    Palette {
        brand: [
            shade(0.7),
            shade(0.5),
            shade(0.35),
            shade(0.18),
            op(accent.hex()),
            op(accent.mix(BLACK, 0.18).hex()),
            op(accent.mix(BLACK, 0.32).hex()),
        ],
        on_brand: if on_white >= 4.5 || on_white >= NEAR_BLACK.contrast(accent) {
            op(0xffffff)
        } else {
            op(NEAR_BLACK.hex())
        },
        ink: ground.map(|g| op(g.hex())).unwrap_or(base.ink),
        wash_near: a(accent.hex(), if light { 0.06 } else { 0.08 }),
        wash_far: a(
            accent.mix(if light { BLACK } else { WHITE }, 0.3).hex(),
            if light { 0.04 } else { 0.035 },
        ),
        selection: a(accent.hex(), if light { 0.28 } else { 0.35 }),
        brand_mid: op(accent.mix(BLACK, 0.28).hex()),
        brand_deep: op(accent.mix(BLACK, 0.42).hex()),
        brand_far: op(accent.mix(WHITE, 0.4).hex()),
        ..base
    }
}

/// apply wears what the daemon's theme status says, and reports whether
/// anything changed (so the caller refreshes the window and the widgets).
pub fn apply(theme: &agentbox_api::Theme) -> bool {
    let next = palette_of(theme);
    let mut w = WORN.write().unwrap_or_else(|e| e.into_inner());
    let changed = *w != next;
    *w = next;
    changed
}

fn parse_hex(s: &str) -> Option<u32> {
    let s = s.trim().trim_start_matches('#');
    (s.len() == 6).then(|| u32::from_str_radix(s, 16).ok())?
}

#[derive(Clone, Copy, PartialEq, Debug)]
struct Rgb(u8, u8, u8);
const WHITE: Rgb = Rgb(255, 255, 255);
const BLACK: Rgb = Rgb(0, 0, 0);
const NEAR_BLACK: Rgb = Rgb(9, 9, 11);

impl From<u32> for Rgb {
    fn from(v: u32) -> Self {
        Rgb((v >> 16) as u8, (v >> 8) as u8, v as u8)
    }
}

impl Rgb {
    fn hex(self) -> u32 {
        (self.0 as u32) << 16 | (self.1 as u32) << 8 | self.2 as u32
    }
    fn mix(self, to: Rgb, amount: f32) -> Rgb {
        let m = |f: u8, t: u8| {
            (f as f32 + (t as f32 - f as f32) * amount)
                .round()
                .clamp(0., 255.) as u8
        };
        Rgb(m(self.0, to.0), m(self.1, to.1), m(self.2, to.2))
    }
    fn luminance(self) -> f32 {
        let l = |v: u8| {
            let s = v as f32 / 255.;
            if s <= 0.03928 {
                s / 12.92
            } else {
                ((s + 0.055) / 1.055).powf(2.4)
            }
        };
        0.2126 * l(self.0) + 0.7152 * l(self.1) + 0.0722 * l(self.2)
    }
    fn contrast(self, other: Rgb) -> f32 {
        let (x, y) = (self.luminance(), other.luminance());
        (x.max(y) + 0.05) / (x.min(y) + 0.05)
    }
    fn readable(self, background: Rgb, toward: Rgb) -> Rgb {
        let mut amount = 0.;
        while amount < 1. {
            let next = self.mix(toward, amount);
            if next.contrast(background) >= 4.5 {
                return next;
            }
            amount += 0.05;
        }
        toward
    }
}

// ── Text, loudest to quietest ─────────────────────────────────────────────
pub fn title() -> Hsla {
    c(worn().title)
}
pub fn primary() -> Hsla {
    c(worn().primary)
}
pub fn secondary() -> Hsla {
    c(worn().secondary)
}
pub fn tertiary() -> Hsla {
    c(worn().tertiary)
}
pub fn muted() -> Hsla {
    c(worn().muted)
}
pub fn subtle() -> Hsla {
    c(worn().subtle)
}
pub fn faint() -> Hsla {
    c(worn().faint)
}
/// ghost is for what isn't read: a grip, a chevron, a divider's dash.
pub fn ghost() -> Hsla {
    c(worn().ghost)
}

// ── Surfaces and lines (translucent, over whatever is behind) ─────────────
pub fn surface_faint() -> Hsla {
    c(worn().surface_faint)
}
pub fn surface() -> Hsla {
    c(worn().surface)
}
pub fn surface_raised() -> Hsla {
    c(worn().surface_raised)
}
pub fn surface_strong() -> Hsla {
    c(worn().surface_strong)
}
pub fn surface_vivid() -> Hsla {
    c(worn().surface_vivid)
}
pub fn line_faint() -> Hsla {
    c(worn().line_faint)
}
pub fn line() -> Hsla {
    c(worn().line)
}
pub fn line_strong() -> Hsla {
    c(worn().line_strong)
}
pub fn line_vivid() -> Hsla {
    c(worn().line_vivid)
}
pub fn line_heavy() -> Hsla {
    c(worn().line_heavy)
}

// ── Grounds ───────────────────────────────────────────────────────────────
/// ink is the window itself, under its two washes.
pub fn ink() -> Hsla {
    c(worn().ink)
}
pub fn wash_near() -> Hsla {
    c(worn().wash_near)
}
pub fn wash_far() -> Hsla {
    c(worn().wash_far)
}
pub fn selection() -> Hsla {
    c(worn().selection)
}
pub fn rail() -> Hsla {
    c(worn().rail)
}
pub fn sunken() -> Hsla {
    c(worn().sunken)
}
pub fn well() -> Hsla {
    c(worn().well)
}
/// overlay is a menu's, a popover's or a toast's ground.
pub fn overlay() -> Hsla {
    c(worn().overlay)
}
/// modal is a dialog's ground.
pub fn modal() -> Hsla {
    c(worn().modal)
}
pub fn scrim() -> Hsla {
    c(worn().scrim)
}
pub fn gloss() -> Hsla {
    c(worn().gloss)
}
pub fn chat() -> Hsla {
    c(worn().chat)
}
pub fn composer() -> Hsla {
    c(worn().composer)
}
/// stage frames another machine's screen, and stays dark in every look.
/// term_background and term_foreground are the terminal's ground and ink
/// (--ab-term-background, --ab-term-foreground).
pub fn term_background() -> Hsla {
    c(match look() {
        Look::Dark => 0x0a0a0fff,
        Look::Light => 0xfbfbfdff,
        Look::Dracula => 0x282a36ff,
        Look::DeepOcean => 0x090b10ff,
    })
}
pub fn term_foreground() -> Hsla {
    c(match look() {
        Look::Dark => 0xe4e4e7ff,
        Look::Light => 0x27272aff,
        Look::Dracula => 0xf8f8f2ff,
        Look::DeepOcean => 0xbabed8ff,
    })
}
pub fn stage() -> Hsla {
    c(worn().stage)
}
pub fn attached_warning() -> Hsla {
    c(worn().attached_warning)
}
pub fn attached_danger() -> Hsla {
    c(worn().attached_danger)
}
pub fn attached_neutral() -> Hsla {
    c(worn().attached_neutral)
}
pub fn panel_top() -> Hsla {
    c(worn().panel_top)
}
pub fn panel_bottom() -> Hsla {
    c(worn().panel_bottom)
}
/// card is an opaque raised ground: a dialog's, a popover's or a floating
/// panel's body, the overlay flattened onto the window.
pub fn card() -> Hsla {
    solid(overlay())
}
pub fn inverted() -> Hsla {
    c(worn().inverted)
}
pub fn inverted_hover() -> Hsla {
    c(worn().inverted_hover)
}
pub fn on_inverted() -> Hsla {
    c(worn().on_inverted)
}
pub fn on_bright() -> Hsla {
    c(worn().on_bright)
}

/// SESSION_HUES are the colours a session, or a person of a shared project,
/// can have (state.SessionColors, lib/sessions.ts SESSION_COLORS).
pub const SESSION_HUES: [&str; 5] = ["rose", "sky", "mint", "lilac", "peach"];

/// session_hue is one of SESSION_HUES as styles.css's --ab-session-* paints
/// it: deeper in the light look, softer in the dark ones.
pub fn session_hue(name: &str) -> Hsla {
    let light = look() == Look::Light;
    c(match (name, light) {
        ("rose", false) => 0xd58a9cff,
        ("rose", true) => 0xcc7189ff,
        ("sky", false) => 0x7fb0d9ff,
        ("sky", true) => 0x5b97cbff,
        ("mint", false) => 0x84c4a0ff,
        ("mint", true) => 0x50a47bff,
        ("lilac", false) => 0xb7a0dcff,
        ("lilac", true) => 0x9a7ccbff,
        (_, false) => 0xdcaa86ff,
        (_, true) => 0xcf8c58ff,
    })
}

/// hex is a colour as #rrggbb, for what takes colours as strings (an SVG).
pub fn hex(color: Hsla) -> String {
    let c = color.to_rgb();
    let b = |v: f32| (v.clamp(0., 1.) * 255.).round() as u8;
    format!("#{:02x}{:02x}{:02x}", b(c.r), b(c.g), b(c.b))
}

/// paper and pitch are the literal ends, for what must not turn with the look:
/// a QR code's modules, a web page's or a recording's backdrop.
pub fn paper() -> Hsla {
    gpui::white()
}
pub fn pitch() -> Hsla {
    gpui::black()
}
/// on_media is text and marks drawn over a recording or a screenshot.
pub fn on_media() -> Hsla {
    gpui::white()
}
/// media_shade darkens a recording under controls or a caption laid on it.
pub fn media_shade(alpha: f32) -> Hsla {
    gpui::black().opacity(alpha)
}
/// merged is GitHub's merged purple, as a PR's chip wears it.
pub fn merged() -> Hsla {
    violet(400)
}
/// label_grey is a label GitHub sent no colour for.
pub fn label_grey() -> Hsla {
    c(op(0x8b949e))
}
/// hashed is a hue picked from a name (a skill's tag): a tint and its text.
pub fn hashed(hue: f32) -> (Hsla, Hsla) {
    if look() == Look::Light {
        (
            gpui::hsla(hue, 0.7, 0.5, 0.14),
            gpui::hsla(hue, 0.75, 0.32, 1.),
        )
    } else {
        (
            gpui::hsla(hue, 0.8, 0.6, 0.22),
            gpui::hsla(hue, 0.9, 0.78, 1.),
        )
    }
}

// ── The brand ─────────────────────────────────────────────────────────────
/// brand is a shade of the accent, 100 (palest, text on a brand tint) to 700
/// (a pressed brand button); 500 is a primary button's fill.
pub fn brand(shade: u16) -> Hsla {
    let i = (shade / 100).clamp(1, 7) as usize - 1;
    c(worn().brand[i])
}
pub fn on_brand() -> Hsla {
    c(worn().on_brand)
}
pub fn brand_mid() -> Hsla {
    c(worn().brand_mid)
}
pub fn brand_deep() -> Hsla {
    c(worn().brand_deep)
}
pub fn brand_far() -> Hsla {
    c(worn().brand_far)
}
/// tint is a colour at an alpha: a wash of a hue behind its own text.
pub fn tint(color: Hsla, alpha: f32) -> Hsla {
    color.opacity(alpha)
}
/// accent is the brand as text and dots: brand-400.
pub fn accent() -> Hsla {
    brand(400)
}
/// claude is Claude's own orange, for its usage meter.
pub fn claude() -> Hsla {
    c(op(0xd97757))
}
pub fn dracula_hue(rgb: u32) -> Hsla {
    c(op(rgb))
}

// ── Status hues (move with legibility, not with the theme) ────────────────
pub fn emerald(shade: u16) -> Hsla {
    let p = worn();
    c(match shade {
        200 => p.emerald[0],
        300 => p.emerald[1],
        _ => p.emerald[2],
    })
}
pub fn amber(shade: u16) -> Hsla {
    let p = worn();
    c(match shade {
        50 => p.amber[0],
        100 => p.amber[1],
        200 => p.amber[2],
        300 => p.amber[3],
        _ => p.amber[4],
    })
}
pub fn rose(shade: u16) -> Hsla {
    let p = worn();
    c(match shade {
        100 => p.rose[0],
        200 => p.rose[1],
        300 => p.rose[2],
        _ => p.rose[3],
    })
}
pub fn sky(shade: u16) -> Hsla {
    let p = worn();
    c(match shade {
        50 => p.sky[0],
        200 => p.sky[1],
        300 => p.sky[2],
        _ => p.sky[3],
    })
}
pub fn violet(shade: u16) -> Hsla {
    let p = worn();
    c(if shade == 300 {
        p.violet[0]
    } else {
        p.violet[1]
    })
}
/// destructive is a deleting confirm's fill and its hover and press: Tailwind's
/// rose 600, 700 and 800, as Electron's destructive button (white on it).
pub fn destructive(step: usize) -> Hsla {
    c(op([0xe11d48, 0xbe123c, 0x9f1239][step.min(2)]))
}
/// running is a working agent's green.
pub fn running() -> Hsla {
    emerald(400)
}
/// starting is amber: starting, paused, waiting on you.
pub fn starting() -> Hsla {
    amber(400)
}
/// error is rose: failed, missing, destructive.
pub fn error() -> Hsla {
    rose(400)
}

/// state_color is an agent's dot: running, paused, missing or asleep.
pub fn state_color(state: &str) -> Hsla {
    match state {
        "running" => running(),
        "paused" | "starting" => starting(),
        "missing" | "error" => error(),
        _ => faint(),
    }
}

/// linear_panel is Electron's `.panel` ground: a faint lift at its top
/// easing toward its bottom.
pub fn linear_panel() -> gpui::Background {
    gpui::linear_gradient(
        180.,
        gpui::linear_color_stop(panel_top(), 0.),
        gpui::linear_color_stop(panel_bottom(), 1.),
    )
}

// ── Elevation ─────────────────────────────────────────────────────────────
/// layers turns one of tokens.rs's elevations into the shadows it is in the
/// look worn now.
fn layers(of: &[tokens::Layer]) -> Vec<BoxShadow> {
    let p = worn();
    of.iter()
        .map(|l| BoxShadow {
            color: c(if l.deep { p.shadow_deep } else { p.shadow_soft }).opacity(l.strength),
            offset: point(px(l.x), px(l.y)),
            blur_radius: px(l.blur),
            spread_radius: px(l.spread),
            inset: false,
        })
        .collect()
}
/// shadow_card is a resting card's: nothing. A panel sits on the window, told
/// apart by its hairline, and only what floats casts a shadow.
pub fn shadow_card() -> Vec<BoxShadow> {
    Vec::new()
}
/// shadow_pop is a menu's or popover's: close and soft.
pub fn shadow_pop() -> Vec<BoxShadow> {
    layers(tokens::POP)
}
/// shadow_composer is the composer's: a close soft drop, so it floats a
/// little over the conversation. Its border says it has the focus, not a ring.
pub fn shadow_composer(_focused: bool) -> Vec<BoxShadow> {
    vec![BoxShadow {
        color: c(worn().shadow_soft),
        offset: point(px(0.), px(8.)),
        blur_radius: px(24.),
        spread_radius: px(-12.),
        inset: false,
    }]
}
/// shadow_drawer is a drawer's, cast over what it slides across:
/// Electron's -20px 0 60px -20px shadow-deep.
pub fn shadow_drawer() -> Vec<BoxShadow> {
    vec![BoxShadow {
        color: c(worn().shadow_deep),
        offset: point(px(-20.), px(0.)),
        blur_radius: px(60.),
        spread_radius: px(-20.),
        inset: false,
    }]
}
/// shadow_deep is --ab-shadow-deep, what floats casts.
pub fn shadow_deep() -> Hsla {
    c(worn().shadow_deep)
}

/// shadow_modal is a dialog's: deep, so it reads above the scrim.
pub fn shadow_modal() -> Vec<BoxShadow> {
    layers(tokens::MODAL)
}
/// glow is a ring of a hue around something that wants a look: the focus
/// ring's colour at a soft spread.
pub fn glow(color: Hsla, strength: f32) -> Vec<BoxShadow> {
    vec![BoxShadow {
        color: color.opacity(0.45 * strength),
        offset: point(px(0.), px(0.)),
        blur_radius: px(12. * strength),
        spread_radius: px(1.),
        inset: false,
    }]
}

/// kbd is a keyboard shortcut's chip, as Electron's <kbd>.
/// MOD is the shortcuts' Mod key as the app writes it: ⌘ on a Mac, Ctrl
/// elsewhere (shortcuts.ts keyName), matched by Modifiers::secondary.
pub const MOD: &str = if cfg!(target_os = "macos") {
    "⌘"
} else {
    "Ctrl"
};

pub fn kbd(keys: impl Into<SharedString>) -> gpui::Div {
    use gpui::{ParentElement, Styled, div};
    div()
        .flex_none()
        .px_1p5()
        .rounded(radius::MD)
        .bg(surface_raised())
        .font_family(MONO_FACE)
        .text_size(text::MICRO)
        .text_color(subtle())
        .child(keys.into())
}

/// key_cap is Electron's Kbd (ui/card.tsx): a key in mono caption, framed
/// with a strong line on the raised surface.
pub fn key_cap(keys: impl Into<SharedString>) -> gpui::Div {
    use gpui::{ParentElement, Styled, div};
    div()
        .flex_none()
        .px_1p5()
        .py(px(1.))
        .rounded(radius::MD)
        .border_1()
        .border_color(line_strong())
        .bg(surface_raised())
        .font_family(MONO_FACE)
        .text_size(text::CAPTION)
        .line_height(px(18.))
        .text_color(tertiary())
        .child(keys.into())
}

/// logo is AgentBox's mark, as Electron's Logo: a box on the brand's
/// gradient, with a gloss across its top and a glow of the brand beneath.
pub fn logo(size: Pixels) -> gpui::Div {
    use gpui::{ParentElement, Styled, div, linear_color_stop, linear_gradient};
    let r = size * (10. / 32.);
    div()
        .relative()
        .flex_none()
        .size(size)
        .rounded(r)
        .flex()
        .items_center()
        .justify_center()
        .bg(linear_gradient(
            135.,
            linear_color_stop(brand(400), 0.),
            linear_color_stop(brand_far(), 1.),
        ))
        .shadow(vec![BoxShadow {
            color: brand(500).opacity(0.7),
            offset: point(px(0.), px(8.)),
            blur_radius: px(24.),
            spread_radius: px(-8.),
            inset: false,
        }])
        .child(
            div()
                .absolute()
                .inset(px(1.))
                .rounded(r - px(1.))
                .bg(linear_gradient(
                    180.,
                    linear_color_stop(gloss(), 0.),
                    linear_color_stop(gpui::transparent_white(), 0.6),
                )),
        )
        .child(
            crate::icons::ic("box")
                .size(size * (18. / 32.))
                .text_color(gpui::white()),
        )
}

// ── Fonts ─────────────────────────────────────────────────────────────────
/// SANS is the app's face, Inter, as Electron bundles it; MONO_FACE is
/// JetBrains Mono. Both are embedded (assets/fonts, Latin subsets, OFL) and
/// registered by `init`, so every platform draws the same letters.
pub const SANS: &str = "Inter";

thread_local! {
    /// The window's text system, for [fit] where a render has no window.
    static TEXT: std::cell::RefCell<Option<std::rc::Rc<gpui::WindowTextSystem>>> =
        const { std::cell::RefCell::new(None) };
}

/// keep_text_system remembers the window's text system for [fit]; the
/// app's root render calls it.
pub fn keep_text_system(window: &Window) {
    TEXT.with(|t| {
        if t.borrow().is_none() {
            *t.borrow_mut() = Some(window.text_system().clone());
        }
    });
}

/// fit is a one-line text as wide as Chromium sets it, to the nearest
/// pixel: GPUI rounds a text's measured width up to the next one, so a row
/// of spans drifts right of Electron's by up to a pixel a span. In Inter
/// (or JetBrains Mono, `mono`) at `size` and `weight`, nowrap.
pub fn fit(
    text: impl Into<SharedString>,
    size: Pixels,
    weight: gpui::FontWeight,
    mono: bool,
) -> gpui::Div {
    fit_with(text.into(), size, weight, mono, false)
}

/// fit_tabular is [fit] in Inter with tabular figures (Tailwind's
/// tabular-nums).
pub fn fit_tabular(
    text: impl Into<SharedString>,
    size: Pixels,
    weight: gpui::FontWeight,
) -> gpui::Div {
    fit_with(text.into(), size, weight, false, true)
}

fn fit_with(
    text: SharedString,
    size: Pixels,
    weight: gpui::FontWeight,
    mono: bool,
    tabular: bool,
) -> gpui::Div {
    use gpui::{ParentElement as _, Styled as _};
    let w = measure(&text, size, weight, mono, tabular);
    gpui::div()
        .flex_none()
        .whitespace_nowrap()
        .text_size(size)
        .font_weight(weight)
        .when(mono, |el| el.font_family(MONO))
        .when(tabular, |el| el.font_features(tabular_features()))
        .when_some(w, |el, w| el.w(px(w)))
        .child(text)
}

/// tracked is one line of Inter with CSS letter-spacing (Tailwind's
/// tracking-*), `spacing` px after each character, which GPUI's text has
/// no setting for: each glyph is painted where Chromium puts it, kerning
/// kept. The box is the line's width, to the nearest pixel, and
/// `line_height` tall; the colour is the text colour around it.
pub fn tracked(
    text: impl Into<SharedString>,
    size: Pixels,
    weight: gpui::FontWeight,
    spacing: f32,
    line_height: Pixels,
) -> gpui::AnyElement {
    use gpui::{IntoElement as _, Styled as _, point};
    let text: SharedString = text.into();
    let n = text.chars().count() as f32;
    let w = measure(&text, size, weight, false, false).map(|w| (w + spacing * n).round());
    gpui::canvas(
        |_, _, _| {},
        move |bounds, _, window, cx| {
            let style = window.text_style();
            let mut font = gpui::font(SANS);
            font.features = sans_features();
            font.weight = weight;
            let run = |len: usize| gpui::TextRun {
                len,
                font: font.clone(),
                color: style.color,
                background_color: None,
                underline: None,
                strikethrough: None,
            };
            let ts = window.text_system().clone();
            let full = ts.shape_line(text.clone(), size, &[run(text.len())], None);
            for (i, (ix, ch)) in text.char_indices().enumerate() {
                if ch == ' ' {
                    continue;
                }
                let x = full.x_for_index(ix) + px(spacing * i as f32);
                let glyph: SharedString = ch.to_string().into();
                let line = ts.shape_line(glyph.clone(), size, &[run(glyph.len())], None);
                let _ = line.paint(
                    bounds.origin + point(x, px(0.)),
                    line_height,
                    gpui::TextAlign::Left,
                    None,
                    window,
                    cx,
                );
            }
        },
    )
    .flex_none()
    .h(line_height)
    .when_some(w, |el, w| el.w(px(w)))
    .into_any_element()
}

/// tracked_words is [tracked] text that wraps between words as a browser
/// wraps it (never inside one: a word wider than the line runs over).
pub fn tracked_words(
    text: &str,
    size: Pixels,
    weight: gpui::FontWeight,
    spacing: f32,
    line_height: Pixels,
) -> gpui::Div {
    use gpui::{ParentElement as _, Styled as _};
    let space =
        measure(" ", size, weight, false, false).unwrap_or(f32::from(size) * 0.28) + spacing;
    gpui::div()
        .flex()
        .flex_wrap()
        .min_w_0()
        .gap_x(px(space))
        .children(
            text.split(' ')
                .filter(|w| !w.is_empty())
                .map(|w| tracked(w.to_string(), size, weight, spacing, line_height)),
        )
}

/// fit_width is the whole-pixel width [fit] gives `text`, once the app's
/// root has rendered.
pub fn fit_width(text: &str, size: Pixels, weight: gpui::FontWeight, mono: bool) -> Option<f32> {
    measure(text, size, weight, mono, false)
}

fn measure(
    text: &str,
    size: Pixels,
    weight: gpui::FontWeight,
    mono: bool,
    tabular: bool,
) -> Option<f32> {
    let mut font = gpui::font(if mono { MONO } else { SANS });
    font.weight = weight;
    if tabular {
        font.features = tabular_features();
    } else if !mono {
        font.features = sans_features();
    }
    let run = gpui::TextRun {
        len: text.len(),
        font,
        color: gpui::black(),
        background_color: None,
        underline: None,
        strikethrough: None,
    };
    TEXT.with(|t| {
        t.borrow()
            .as_ref()
            .map(|ts| f32::from(ts.layout_line(text, size, &[run], None).width).round())
    })
}

/// text_width is `text`'s width on one line, in Inter at `size`.
pub fn text_width(window: &gpui::Window, text: &str, size: Pixels) -> f32 {
    let mut font = gpui::font(SANS);
    font.features = sans_features();
    let run = gpui::TextRun {
        len: text.len(),
        font,
        color: gpui::black(),
        background_color: None,
        underline: None,
        strikethrough: None,
    };
    f32::from(
        window
            .text_system()
            .layout_line(text, size, &[run], None)
            .width,
    )
}

/// balanced_width is the width that splits `text` (Inter at `size`) into
/// lines of about equal length within `max`, as CSS's text-wrap: balance
/// (Tailwind's text-balance) does: `max` when it fits on one line.
pub fn balanced_width(window: &gpui::Window, text: &str, size: Pixels, max: Pixels) -> Pixels {
    let mut font = gpui::font(SANS);
    font.features = sans_features();
    let run = gpui::TextRun {
        len: text.len(),
        font,
        color: gpui::black(),
        background_color: None,
        underline: None,
        strikethrough: None,
    };
    let w = f32::from(
        window
            .text_system()
            .layout_line(text, size, &[run], None)
            .width,
    );
    let max_f = f32::from(max);
    if w <= max_f {
        return max;
    }
    let lines = (w / max_f).ceil();
    px((w / lines).ceil() + f32::from(size) * 0.5).min(max)
}

/// sans_features are the Inter alternates Electron's body turns on
/// (styles.css: font-feature-settings "cv11", "ss01"), as they come out
/// there: the open digits. Its Inter (@fontsource-variable/inter) draws the
/// double-storey a whatever cv11 says, so the native app keeps it too.
pub fn sans_features() -> gpui::FontFeatures {
    gpui::FontFeatures(std::sync::Arc::new(vec![("ss01".into(), 1)]))
}
/// tabular_features is sans_features with Tailwind's `tabular-nums`
/// (tnum): figures of one width, for counts and clocks.
pub fn tabular_features() -> gpui::FontFeatures {
    gpui::FontFeatures(std::sync::Arc::new(vec![
        ("ss01".into(), 1),
        ("tnum".into(), 1),
    ]))
}
pub const MONO_FACE: &str = "JetBrains Mono";

/// CHAT is Inter for chat Markdown: Inter's Regular, and its SemiBold
/// registered as the family's Bold. gpui-base sets `**strong**` at 700,
/// .chat-markdown's `strong` is 600 (assets/fonts/InterChat-*, renamed
/// copies of Inter's).
pub const CHAT: &str = "Inter Chat";

static FONTS: &[&[u8]] = &[
    include_bytes!("../assets/fonts/Inter-Regular.ttf"),
    include_bytes!("../assets/fonts/Inter-Medium.ttf"),
    include_bytes!("../assets/fonts/Inter-SemiBold.ttf"),
    include_bytes!("../assets/fonts/Inter-Bold.ttf"),
    include_bytes!("../assets/fonts/InterChat-Regular.ttf"),
    include_bytes!("../assets/fonts/InterChat-Bold.ttf"),
    include_bytes!("../assets/fonts/JetBrainsMono-Regular.ttf"),
    include_bytes!("../assets/fonts/JetBrainsMono-Medium.ttf"),
    include_bytes!("../assets/fonts/JetBrainsMono-Bold.ttf"),
];

/// MONO is the monospaced font for code laid out in columns.
pub const MONO: &str = MONO_FACE;

/// mono is the font for monospaced text anywhere in the app: [MONO].
pub fn mono() -> &'static str {
    MONO
}

/// init registers the fonts and dresses gpui-component's widgets (inputs,
/// menus, tooltips, buttons, scrollbars) in the palette worn now.
pub fn init(cx: &mut App) {
    let fonts = FONTS
        .iter()
        .map(|f| std::borrow::Cow::Borrowed(*f))
        .collect();
    if let Err(e) = cx.text_system().add_fonts(fonts) {
        eprintln!("agentbox-native: fonts: {e}");
    }
    sync_widgets(cx);
}

/// sync_widgets copies the worn palette into gpui-component's theme, so its
/// widgets wear the same roles as everything drawn here; call it after
/// `apply` reports a change.
pub fn sync_widgets(cx: &mut App) {
    use gpui_component::{Theme, ThemeMode};
    let mode = if look() == Look::Light {
        ThemeMode::Light
    } else {
        ThemeMode::Dark
    };
    Theme::change(mode, None, cx);
    let t = Theme::global_mut(cx);
    t.font_family = SharedString::from(SANS);
    // gpui-component makes this the window's rem: 16px, as a browser's, so
    // text_sm() and friends are the sizes Electron's classes are.
    t.font_size = px(16.);
    t.mono_font_family = SharedString::from(MONO_FACE);
    t.mono_font_size = text::UI;
    t.radius = radius::MD;
    t.radius_lg = radius::LG;
    t.shadow = true;
    let col = &mut t.colors;
    col.background = ink();
    col.foreground = primary();
    col.border = line_strong();
    col.input = line_strong();
    col.ring = brand(400);
    col.selection = selection();
    col.caret = brand(400);
    col.muted = surface();
    col.muted_foreground = muted();
    col.accent = surface_strong();
    col.accent_foreground = title();
    col.primary = brand(500);
    col.primary_hover = brand(600);
    col.primary_active = brand(700);
    col.primary_foreground = on_brand();
    col.secondary = surface_raised();
    col.secondary_hover = surface_strong();
    col.secondary_active = surface_vivid();
    col.secondary_foreground = secondary();
    col.danger = rose(400);
    col.danger_foreground = on_bright();
    col.popover = solid(overlay());
    col.popover_foreground = primary();
    col.list = gpui::transparent_black();
    col.list_hover = surface_strong();
    col.list_active = tint(brand(400), 0.14);
    col.list_active_border = tint(brand(400), 0.35);
    col.scrollbar = gpui::transparent_black();
    col.scrollbar_thumb = line_vivid();
    col.scrollbar_thumb_hover = line_heavy();
    col.link = brand(300);
    col.link_hover = brand(200);
    col.success = emerald(400);
    col.warning = amber(400);
    col.info = sky(400);
}

/// solid flattens a translucent ground onto the window, for widgets that
/// paint without a backdrop to blend against.
/// layered is translucent colours laid one over another on the window's
/// ink, as one opaque colour: for a box that casts a shadow, which GPUI
/// paints under the whole box and so shows through a translucent fill
/// (a browser's box-shadow stays outside it).
pub fn layered(colors: &[Hsla]) -> Hsla {
    let mut base = ink().to_rgb();
    for c in colors {
        let top = c.to_rgb();
        let m = |b: f32, t: f32| b + (t - b) * top.a;
        base = gpui::Rgba {
            r: m(base.r, top.r),
            g: m(base.g, top.g),
            b: m(base.b, top.b),
            a: 1.,
        };
    }
    base.into()
}

pub fn solid(color: Hsla) -> Hsla {
    let base = ink().to_rgb();
    let top = color.to_rgb();
    let m = |b: f32, t: f32| b + (t - b) * top.a;
    gpui::Rgba {
        r: m(base.r, top.r),
        g: m(base.g, top.g),
        b: m(base.b, top.b),
        a: 1.,
    }
    .into()
}

/// window_washes is the window's ground: ink with Electron's two washes in its
/// top corners (the body's radial gradients), drawn as soft blurred glows.
pub fn window_washes(window: &Window) -> impl gpui::IntoElement {
    use gpui::{ParentElement, Styled, div};
    let w = window.viewport_size().width;
    let glow = |color: Hsla, size: Pixels| {
        div()
            .absolute()
            .size(size)
            .rounded_full()
            .shadow(vec![BoxShadow {
                color,
                offset: point(px(0.), px(0.)),
                blur_radius: size * 0.6,
                spread_radius: size * 0.1,
                inset: false,
            }])
    };
    div()
        .absolute()
        .inset_0()
        .overflow_hidden()
        .child(
            glow(wash_near(), px(520.))
                .left(px(-260.) - w * 0.08)
                .top(px(-380.)),
        )
        .child(
            glow(wash_far(), px(420.))
                .left(w * 1.08 - px(210.))
                .top(px(-320.)),
        )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn looks_follow_the_setting() {
        let mut th = agentbox_api::Theme {
            appearance: "follow".into(),
            ..Default::default()
        };
        assert_eq!(look_of(&th), Look::Dark, "nothing to follow is dark");
        th.available = true;
        th.mode = "light".into();
        assert_eq!(look_of(&th), Look::Light);
        th.appearance = "dark".into();
        assert_eq!(look_of(&th), Look::Dark);
        th.appearance = "dracula".into();
        assert_eq!(look_of(&th), Look::Dracula);
        th.appearance = "deep-ocean".into();
        assert_eq!(look_of(&th), Look::DeepOcean);
        assert_eq!(parse_hex("#7aa2f7"), Some(0x7aa2f7));
        assert_eq!(parse_hex("nope"), None);
    }

    #[test]
    fn own_looks_are_the_tokens() {
        let dark = palette_of(&agentbox_api::Theme::default());
        assert_eq!(dark, DARK);
        assert_eq!(DARK.brand[4], 0xff6936ff);
        assert_eq!(LIGHT.primary, 0x191915ff);
        assert_eq!(DARK.chat, DARK.ink, "the conversation is the window");
        assert_eq!(LIGHT.chat, LIGHT.ink);
        assert_eq!(DRACULA.chat, 0x282a36ff);
        assert_eq!(
            DRACULA.ink, DARK.ink,
            "Dracula's window comes from its theme"
        );
        assert_eq!(DEEP_OCEAN.chat, 0x0f111aff);
        assert_eq!(
            DEEP_OCEAN.ink, DARK.ink,
            "Deep Ocean's window comes from its theme"
        );
    }

    /// tokens.rs is generated from the JSON the Electron app's tokens.css is
    /// generated from: a JSON changed without `node desktop/scripts/tokens.mjs`
    /// fails here.
    #[test]
    fn tokens_are_generated_from_the_shared_json() {
        let source = include_str!("../../../../desktop/src/shared/design-tokens.json");
        let mut h: u32 = 0x811c9dc5;
        for b in source.bytes() {
            h ^= b as u32;
            h = h.wrapping_mul(0x01000193);
        }
        assert_eq!(
            h,
            tokens::SOURCE_HASH,
            "design-tokens.json changed: run node desktop/scripts/tokens.mjs"
        );
    }

    /// Every text role reads 4.5:1 on the window, the chat and the composer,
    /// in both of the app's own looks.
    #[test]
    fn text_reads_on_every_ground() {
        for p in [DARK, LIGHT] {
            for ground in [p.ink, p.chat, p.composer] {
                let ground = Rgb::from(ground >> 8);
                for text in [
                    p.title,
                    p.primary,
                    p.secondary,
                    p.tertiary,
                    p.muted,
                    p.subtle,
                    p.faint,
                ] {
                    let c = Rgb::from(text >> 8).contrast(ground);
                    assert!(c >= 4.5, "{:?}: {text:#x} is {c:.2}:1", p.look);
                }
            }
        }
    }

    /// A followed theme's ramp is lib/theme.ts's: its 500 is the accent, its
    /// text shades reach 4.5:1 on the window, and the window is the theme's
    /// background a third of the way to black.
    #[test]
    fn a_followed_accent_derives_the_ramp() {
        let th = agentbox_api::Theme {
            appearance: "follow".into(),
            available: true,
            mode: "dark".into(),
            accent: "#7aa2f7".into(),
            background: "#1a1b26".into(),
            ..Default::default()
        };
        let p = palette_of(&th);
        assert_eq!(p.brand[4] >> 8, 0x7aa2f7);
        let ink = Rgb::from(p.ink >> 8);
        assert_eq!(ink, Rgb::from(0x1a1b26).mix(BLACK, 0.35));
        for s in &p.brand[..4] {
            assert!(Rgb::from(s >> 8).contrast(ink) >= 4.5);
        }
        assert_eq!(
            p.on_brand,
            op(NEAR_BLACK.hex()),
            "white doesn't read on a pale blue"
        );
        assert_eq!(p.title, DARK.title, "the text ramp is the look's own");
    }
}
