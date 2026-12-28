mod cli;
mod config;
mod diff;
mod fs_guard;
mod index;
mod inventory;
mod links;
mod metadata;
mod owned;
mod parse;
mod preview;
mod rpc;
mod security;
mod sources;
mod stats;
mod types;

#[cfg(test)]
mod tests;

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    if !args.is_empty() {
        let code = cli::run_cli(&args);
        std::process::exit(code);
    }
    if let Err(err) = rpc::serve_stdio() {
        eprintln!("{err}");
        std::process::exit(1);
    }
}
