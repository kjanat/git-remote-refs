#![no_std]
#![forbid(unsafe_code)]

extern crate alloc;

mod discovery;
mod error;
mod fetch;
mod http;
mod object;
mod oid;
mod pack;
mod pkt;
mod refs;
mod resolve;

pub use discovery::Capabilities;
pub use discovery::Discovery;
pub use discovery::DiscoveryDecoder;
pub use discovery::parse_advertisement;
pub use discovery::parse_discovery;
pub use error::Error;
pub use fetch::FetchDecoder;
pub use fetch::Fetched;
pub use fetch::parse_fetch;
pub use fetch::parse_fetch_objects;
pub use http::Method;
pub use http::Remote;
pub use http::Request;
pub use http::Response;
pub use object::Commit;
pub use object::Kind;
pub use object::Object;
pub use object::Signature;
pub use object::Tag;
pub use object::TreeEntry;
pub use object::object_id;
pub use oid::ObjectFormat;
pub use oid::ObjectId;
pub use pack::Limits;
pub use refs::Ref;
pub use refs::RefList;
pub use refs::RefListDecoder;
pub use refs::check_ref_name;
pub use refs::parse_ls_refs;
pub use resolve::Resolution;
pub use resolve::candidates;
pub use resolve::resolve;
