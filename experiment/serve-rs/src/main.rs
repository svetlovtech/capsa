//! A skeleton of the capsa server: two routes and one query, nothing more.
//!
//! The configuration comes from the environment as capsa's two settings are
//! named: `CAPSA_HTTP_ADDR`, where it listens, and `CAPSA_DATABASE_URL`, the
//! database `/readyz` asks `SELECT 1` of. `/healthz` answers without the
//! database; every other path is 404. Each probe of `/readyz` opens one
//! connection of its own: a floor, not a server.

use std::env;

use postgres::{Client, NoTls};
use tiny_http::{Response, Server};

fn main() {
    let addr = env::var("CAPSA_HTTP_ADDR").unwrap_or_else(|_| "127.0.0.1:8116".to_string());
    let database_url = env::var("CAPSA_DATABASE_URL").expect("CAPSA_DATABASE_URL is required");
    let server = Server::http(&addr).expect("the address to listen on");

    for request in server.incoming_requests() {
        let status = match request.url() {
            "/healthz" => 200,
            "/readyz" => ready(&database_url),
            _ => 404,
        };
        let body = if status == 200 { "ok" } else { "" };
        let _ = request.respond(Response::from_string(body).with_status_code(status));
    }
}

/// `SELECT 1` over one connection: 200 when the database answers, 503 otherwise.
fn ready(database_url: &str) -> u16 {
    let mut client = match Client::connect(database_url, NoTls) {
        Ok(client) => client,
        Err(_) => return 503,
    };
    match client.query_one("SELECT 1", &[]) {
        Ok(_) => 200,
        Err(_) => 503,
    }
}
