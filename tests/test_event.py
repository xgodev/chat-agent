import pytest

from chat_agent.domain.event import Attachment, ChatRequest, InvalidEvent, parse_event
from tests.conftest import USER, plain_event, slash_event


def test_slash_command_event_becomes_request_with_command_and_question() -> None:
    assert parse_event(slash_event()) == ChatRequest(
        space="spaces/AAA",
        thread="spaces/AAA/threads/T1",
        command="docs",
        question="what is billing?",
        user=USER,
        direct=False,
    )


def test_direct_message_with_the_bot_is_direct_and_answered_outside_a_thread() -> None:
    request = parse_event(slash_event(space_type="DIRECT_MESSAGE"))
    assert request is not None
    assert request.direct is True
    assert request.thread is None


def test_direct_message_inside_a_thread_is_answered_in_that_thread() -> None:
    event = slash_event(space_type="DIRECT_MESSAGE")
    event["message"]["threadReply"] = True
    request = parse_event(event)
    assert request is not None
    assert request.thread == "spaces/AAA/threads/T1"


def test_message_without_slash_command_has_no_command() -> None:
    request = parse_event(plain_event("  hi  "))
    assert request is not None
    assert request.command is None
    assert request.question == "hi"


@pytest.mark.parametrize(
    "text",
    ["/token claude sk-ant-oat01-abc", "  /token\n claude\nsk-ant-oat01-abc"],
)
def test_slash_command_typed_as_text_is_still_a_command(text: str) -> None:
    request = parse_event(plain_event(text))
    assert request is not None
    assert request.command == "token"
    assert request.question.split() == ["claude", "sk-ant-oat01-abc"]


def test_non_message_event_is_ignored() -> None:
    assert (
        parse_event({"type": "ADDED_TO_SPACE", "space": {"name": "spaces/AAA"}}) is None
    )


@pytest.mark.parametrize(
    "event",
    [
        {"type": "MESSAGE"},
        {"type": "MESSAGE", "space": {"name": "spaces/AAA"}},
        {"type": "MESSAGE", "space": {}, "message": {"thread": {"name": "t"}}},
        {"type": "MESSAGE", "space": {"name": "s"}, "message": {"thread": {}}},
        {
            "type": "MESSAGE",
            "space": {"name": "s"},
            "message": {"thread": {"name": "t"}},
        },
    ],
)
def test_message_event_missing_space_thread_or_user_is_invalid(
    event: dict[str, object],
) -> None:
    with pytest.raises(InvalidEvent):
        parse_event(event)


def test_lone_slash_is_an_empty_command() -> None:
    request = parse_event(plain_event(" / "))
    assert request is not None
    assert (request.command, request.question) == ("", "")


UPLOAD = {
    "name": "spaces/AAA/messages/M2/attachments/A1",
    "contentName": "report.pdf",
    "contentType": "application/pdf",
    "attachmentDataRef": {"resourceName": "spaces/AAA/attachments/R1"},
    "source": "UPLOADED_CONTENT",
}
DRIVE = {
    "name": "spaces/AAA/messages/M2/attachments/A2",
    "contentName": "spreadsheet",
    "contentType": "application/vnd.google-apps.spreadsheet",
    "driveDataRef": {"driveFileId": "D1"},
    "source": "DRIVE_FILE",
}


def test_uploaded_attachment_comes_with_its_media_resource() -> None:
    event = plain_event("resume isso")
    event["message"]["attachment"] = [UPLOAD]
    request = parse_event(event)
    assert request is not None
    assert request.question == "resume isso"
    assert request.attachments == (
        Attachment(
            name="report.pdf",
            content_type="application/pdf",
            resource="spaces/AAA/attachments/R1",
            drive_file=None,
        ),
    )


def test_message_with_only_an_attachment_has_an_empty_question() -> None:
    event = plain_event("")
    del event["message"]["argumentText"]
    event["message"]["attachment"] = [UPLOAD]
    request = parse_event(event)
    assert request is not None
    assert request.question == ""
    assert len(request.attachments) == 1


def test_drive_attachment_comes_with_its_drive_file_and_no_media_resource() -> None:
    event = plain_event("")
    event["message"]["attachment"] = [DRIVE]
    request = parse_event(event)
    assert request is not None
    assert request.attachments == (
        Attachment(
            name="spreadsheet",
            content_type="application/vnd.google-apps.spreadsheet",
            resource=None,
            drive_file="D1",
        ),
    )


def test_message_without_attachment_has_none() -> None:
    request = parse_event(plain_event())
    assert request is not None
    assert request.attachments == ()
