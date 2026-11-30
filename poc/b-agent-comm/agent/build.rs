// Kompiliert den Protobuf-Vertrag ohne externes protoc (protox ist ein Rust-Compiler).
fn main() -> Result<(), Box<dyn std::error::Error>> {
    let proto = "../proto/daemonica/agent/v1/agent.proto";
    println!("cargo:rerun-if-changed={proto}");
    let fds = protox::compile([proto], ["../proto"])?;
    tonic_prost_build::configure()
        .build_server(false)
        .compile_fds(fds)?;
    Ok(())
}
