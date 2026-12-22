//! Shared discovery and listing state for the two Wasm host interfaces.

use git_remote_refs as git;
use git_remote_refs::Capabilities;
use git_remote_refs::Discovery;
use git_remote_refs::Error;
use git_remote_refs::RefList;
use git_remote_refs::Request;
use git_remote_refs::Response;

// Neither host interface carries a request ID. Keep the slot occupied until
// the host delivers the outstanding reply, even across rediscovery.
#[derive(Default)]
enum Listing {
    #[default]
    Idle,
    Pending(Vec<String>, Box<git::RefListDecoder>),
    Stale,
}

/// One remote's last discovery and listing exchange.
#[derive(Default)]
pub struct State {
    discovery: Option<Discovery>,
    incoming: git::DiscoveryDecoder,
    list: Option<RefList>,
    listing: Listing,
}

fn not_ready() -> Error {
    Error::Protocol("discovery has not completed")
}

impl State {
    fn invalidate(&mut self) {
        self.list = None;
        if matches!(self.listing, Listing::Pending(..)) {
            self.listing = Listing::Stale;
        }
        self.discovery = None;
    }

    /// The first discovery chunk invalidates previous observations.
    pub fn push_discovery(&mut self, chunk: &[u8]) {
        self.invalidate();
        self.incoming.push(chunk);
    }

    /// Complete a streamed or one-shot reply, including failures.
    pub fn accept_discovery(&mut self, reply: &Response<'_>) -> Result<(), Error> {
        self.invalidate();
        self.discovery = Some(std::mem::take(&mut self.incoming).finish(reply)?);
        Ok(())
    }

    /// Returns the last successful discovery until the next attempt.
    pub fn discovery(&self) -> Result<&Discovery, Error> {
        self.discovery.as_ref().ok_or_else(not_ready)
    }

    /// Returns the capabilities needed to build and parse v2 requests.
    pub fn capabilities(&self) -> Result<&Capabilities, Error> {
        match self.discovery()? {
            Discovery::V2(capabilities) => Ok(capabilities),
            Discovery::V0(_) => Err(Error::UnsupportedFeature("Git protocol v2")),
        }
    }

    /// Filters a legacy advertisement locally or reserves the single v2 reply slot.
    pub fn list_request(
        &mut self,
        remote: &git::Remote,
        prefixes: Vec<String>,
    ) -> Result<Option<Request>, Error> {
        let borrowed: Vec<&str> = prefixes.iter().map(String::as_str).collect();
        match self.discovery()? {
            Discovery::V0(list) => {
                // Keep the full advertisement for later queries, but only copy matches.
                let mut selected = RefList {
                    format: list.format,
                    refs: Default::default(),
                    unborn: Default::default(),
                    prefixes: None,
                }
                .restrict(&borrowed)?;
                selected.refs = list
                    .refs
                    .iter()
                    .filter(|(name, _)| selected.covers(name))
                    .map(|(name, value)| (name.clone(), value.clone()))
                    .collect();
                selected.unborn = list
                    .unborn
                    .iter()
                    .filter(|(name, _)| selected.covers(name))
                    .map(|(name, value)| (name.clone(), value.clone()))
                    .collect();
                self.list = Some(selected);
                Ok(None)
            }
            Discovery::V2(capabilities) => {
                if !matches!(self.listing, Listing::Idle) {
                    return Err(Error::Protocol("a ref listing reply is still outstanding"));
                }
                let request = remote.ls_refs_request(capabilities, &borrowed)?;
                let decoder = git::RefListDecoder::new(capabilities);
                self.list = None;
                self.listing = Listing::Pending(prefixes, Box::new(decoder));
                Ok(Some(request))
            }
        }
    }

    /// Keep a streamed listing private until its HTTP exchange completes.
    pub fn push_list(&mut self, chunk: &[u8]) -> Result<(), Error> {
        match &mut self.listing {
            Listing::Pending(_, decoder) => decoder.push(chunk),
            Listing::Stale => return Err(Error::Protocol("ref listing predates rediscovery")),
            Listing::Idle => return Err(Error::Protocol("no ref listing request is pending")),
        }
        Ok(())
    }

    /// Consumes the outstanding reply once, including transport errors and stale replies.
    pub fn accept_list(&mut self, reply: &Response<'_>) -> Result<(), Error> {
        let pending = std::mem::take(&mut self.listing);
        self.capabilities()?;
        let (prefixes, decoder) = match pending {
            Listing::Pending(prefixes, decoder) => (prefixes, decoder),
            Listing::Stale => return Err(Error::Protocol("ref listing predates rediscovery")),
            Listing::Idle => return Err(Error::Protocol("no ref listing request is pending")),
        };
        let borrowed: Vec<&str> = prefixes.iter().map(String::as_str).collect();
        self.list = Some(decoder.finish(reply, &borrowed)?);
        Ok(())
    }

    /// Returns the completed listing until rediscovery or the next listing starts.
    pub fn list(&self) -> Result<&RefList, Error> {
        self.list.as_ref().ok_or_else(not_ready)
    }
}
